package mail

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// A credential ManageSieve refuses is an operator-actionable condition, not
// an unclassifiable fault.
//
// # The incident
//
// Production logged, for weeks and on every visit to Settings,
//
//	jmap: method failed with serverFail ... method: FilterRule/get ...
//	connecting managesieve for account 2: sieve: sieve: authentication failed
//
// The cause was a Mailcow app password registered with `moovctl account add
// -app-password` that had been created by hand WITHOUT sieve_access: Mailcow's
// app-password check denies a right password for a service its row does not
// grant (functions.auth.inc.php: `$row[$key] != '1'` => denied). IMAP kept
// working, so nothing else noticed. The client got serverFail — "an
// unexpected or unknown error" — for a condition that is entirely expected
// and has exactly one fix. These tests pin that it is now answered as what it
// is: forbidden, with the sentence an administrator needs.

// rejectingSieve is fakeSieve with every ManageSieve-backed call failing the
// way the real adapter now fails when Dovecot refuses the stored credential.
type rejectingSieve struct {
	*fakeSieve
}

// credentialRejected is the adapter's error shape, cause chain included, so
// the classification is tested through the wrapping a real call produces.
func credentialRejected() error {
	return fmt.Errorf("connecting managesieve for account 1: %w: %w",
		ErrSieveCredentialRejected, errors.New("sieve: sieve: authentication failed for user@example.test"))
}

func (rejectingSieve) ListScripts(context.Context, int64) ([]SieveScriptInfo, error) {
	return nil, credentialRejected()
}

func (rejectingSieve) CreateScript(context.Context, int64, string, []byte) (SieveScriptInfo, error) {
	return SieveScriptInfo{}, credentialRejected()
}

func (rejectingSieve) GetVacation(context.Context, int64) (VacationValue, error) {
	return VacationValue{}, credentialRejected()
}

func (rejectingSieve) SetVacation(context.Context, int64, VacationValue) error {
	return credentialRejected()
}

func (rejectingSieve) GetFilters(context.Context, int64) (FilterConfig, error) {
	return FilterConfig{}, credentialRejected()
}

func (rejectingSieve) PutFilters(context.Context, int64, []FilterRuleValue, ForwardAllValue) error {
	return credentialRejected()
}

func newRejectingE6Fixture() *e6Fixture {
	f := newE6Fixture()
	rs := rejectingSieve{fakeSieve: f.sieve}
	f.deps.Sieve = rs
	f.deps.Vacation = rs
	f.deps.Filters = rs
	f.deps.Forwarding = rs
	return f
}

// assertCredentialExplained checks the wire answer names the fix and leaks
// nothing internal (no account id, no address, no Go error text).
func assertCredentialExplained(t *testing.T, where, errType, description string) {
	t.Helper()
	if errType != "forbidden" {
		t.Errorf("%s: type = %q, want forbidden (not serverFail: the condition is known and has one fix)", where, errType)
	}
	if !strings.Contains(description, "Sieve") {
		t.Errorf("%s: description %q does not name Sieve access as the missing permission", where, description)
	}
	for _, leak := range []string{"user@example.test", "account 1", "authentication failed"} {
		if strings.Contains(description, leak) {
			t.Errorf("%s: description %q leaks internal error text %q", where, description, leak)
		}
	}
}

func TestSieveCredentialRejectedIsForbiddenOnReads(t *testing.T) {
	acct := testAccountJMAPID()
	for _, tc := range []struct{ method, args string }{
		{"FilterRule/get", fmt.Sprintf(`{"accountId":%q,"ids":null}`, acct)},
		{"Forwarding/get", fmt.Sprintf(`{"accountId":%q,"ids":null}`, acct)},
		{"VacationResponse/get", fmt.Sprintf(`{"accountId":%q,"ids":null}`, acct)},
		{"SieveScript/get", fmt.Sprintf(`{"accountId":%q,"ids":null}`, acct)},
	} {
		t.Run(tc.method, func(t *testing.T) {
			f := newRejectingE6Fixture()
			_, errName, errArgs := f.e6CallRaw(t, tc.method, tc.args)
			if errName == "" {
				t.Fatalf("%s succeeded against a rejected credential", tc.method)
			}
			assertCredentialExplained(t, tc.method, errName, errArgs)
		})
	}
}

func TestSieveCredentialRejectedIsForbiddenOnWrites(t *testing.T) {
	acct := testAccountJMAPID()

	t.Run("VacationResponse/set", func(t *testing.T) {
		f := newRejectingE6Fixture()
		out, errName, errArgs := f.e6CallRaw(t, "VacationResponse/set",
			fmt.Sprintf(`{"accountId":%q,"update":{"singleton":{"isEnabled":false}}}`, acct))
		if errName != "" {
			// A method-level answer is acceptable only if it is the explained one.
			assertCredentialExplained(t, "VacationResponse/set", errName, errArgs)
			return
		}
		se := credentialSetErrorOf(t, out, "notUpdated", "singleton")
		assertCredentialExplained(t, "VacationResponse/set", se["type"], se["description"])
	})

	t.Run("SieveScript/set", func(t *testing.T) {
		f := newRejectingE6Fixture()
		blobID := f.uploadScript("b1", "keep;")
		out, errName, errArgs := f.e6CallRaw(t, "SieveScript/set",
			fmt.Sprintf(`{"accountId":%q,"create":{"k1":{"name":"mine","blobId":%q}}}`, acct, blobID))
		if errName != "" {
			assertCredentialExplained(t, "SieveScript/set", errName, errArgs)
			return
		}
		se := credentialSetErrorOf(t, out, "notCreated", "k1")
		assertCredentialExplained(t, "SieveScript/set", se["type"], se["description"])
	})
}

// credentialSetErrorOf extracts one SetError from a /set response as strings.
func credentialSetErrorOf(t *testing.T, out map[string]any, bucket, id string) map[string]string {
	t.Helper()
	m, ok := out[bucket].(map[string]any)
	if !ok {
		t.Fatalf("%s missing from %v", bucket, out)
	}
	raw, ok := m[id].(map[string]any)
	if !ok {
		t.Fatalf("%s[%s] missing from %v", bucket, id, out)
	}
	se := map[string]string{}
	for k, v := range raw {
		se[k] = fmt.Sprint(v)
	}
	return se
}

// Any OTHER failure still degrades to serverFail: the classification is
// for this one known condition, not a blanket that would hide real faults.
func TestUnrelatedSieveFailureStaysServerFail(t *testing.T) {
	me := serverFail("reading the filter rules", errors.New("connecting managesieve for account 1: dial tcp: connection refused"))
	if me.Code != "serverFail" {
		t.Errorf("code = %q, want serverFail for an unclassified failure", me.Code)
	}
}

// writeRejectingSieve reads fine and refuses only the push: the per-object
// SetError branches (not the method-level read before them) are what this
// drives.
type writeRejectingSieve struct {
	*fakeSieve
}

func (writeRejectingSieve) SetVacation(context.Context, int64, VacationValue) error {
	return credentialRejected()
}

func (writeRejectingSieve) PutFilters(context.Context, int64, []FilterRuleValue, ForwardAllValue) error {
	return credentialRejected()
}

func TestSieveCredentialRejectedOnPushIsAForbiddenSetError(t *testing.T) {
	acct := testAccountJMAPID()
	for _, tc := range []struct{ method, args string }{
		{"VacationResponse/set", fmt.Sprintf(`{"accountId":%q,"update":{"singleton":{"isEnabled":false}}}`, acct)},
		{"Forwarding/set", fmt.Sprintf(`{"accountId":%q,"update":{"singleton":{"enabled":false}}}`, acct)},
	} {
		t.Run(tc.method, func(t *testing.T) {
			f := newE6Fixture()
			ws := writeRejectingSieve{fakeSieve: f.sieve}
			f.deps.Vacation = ws
			f.deps.Filters = ws
			out := f.e6Call(t, tc.method, tc.args)
			se := credentialSetErrorOf(t, out, "notUpdated", "singleton")
			assertCredentialExplained(t, tc.method, se["type"], se["description"])
		})
	}
}

package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/GrupoNU/moov/internal/jmap"
)

// The invariant: an unclassified failure is logged with its cause.
//
// These tests exist because the opposite was shipped. A real organizer opened
// a message and it did not get marked read; the server answered
//
//	"notUpdated": {"elxo": {"type":"serverFail",
//	               "description":"applying keywords failed"}}
//
// and wrote NOTHING to the log. The wrapped cause the write path had built all
// the way up was discarded in writeSetError's default branch, so an operator
// with root on the box was exactly as blind as the client: six hours of
// production logs contained not one line about it.
//
// Every test below fails if a refactor drops the logging again.

// captureFaults builds a Deps whose fault log is captured, with the buffer.
func captureFaults() (*fakeReaders, *Deps, *bytes.Buffer) {
	f, d := setFixture()
	var buf bytes.Buffer
	d.Log = slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelError}))
	return f, d, &buf
}

// TestUnclassifiedWriteFailureIsLoggedWithItsCause is the regression test for
// the incident itself: the exact request the consumer sent, against a writer
// that fails with an error this server cannot classify.
func TestUnclassifiedWriteFailureIsLoggedWithItsCause(t *testing.T) {
	f, d, buf := captureFaults()
	// The shape the real failure had: a wrapped cause with real context,
	// matching none of the sentinels writeSetError knows.
	f.writeErr = errors.New(`adding flags: selecting "INBOX" for a write: connecting for a write: dial tcp: refused`)

	resp := callGet(t, d.handleEmailSet, setArgs(
		`"update":{"`+emailID(10)+`":{"keywords/$seen":true}}`))

	// The wire answer must NOT change: the blind serverFail is deliberate.
	e := setErrorOf(t, resp, "notUpdated", emailID(10))
	if e["type"] != "serverFail" {
		t.Fatalf("type = %v, want serverFail", e["type"])
	}
	if e["description"] != "applying keywords failed" {
		t.Fatalf("description = %v, want the blind one", e["description"])
	}
	if strings.Contains(asString(e["description"]), "dial tcp") {
		t.Error("the internal cause leaked onto the wire")
	}

	// The log line must carry everything an operator needs to act.
	line := buf.String()
	if line == "" {
		t.Fatal("an unclassified Email/set failure wrote NOTHING to the log — this is the defect")
	}
	for _, want := range []string{
		"dial tcp: refused", // the real cause, which the client never saw
		"adding flags",      // the context the write path wrapped it with
		"applying keywords", // which operation
		"recordId=10",       // which message
	} {
		if !strings.Contains(line, want) {
			t.Errorf("the fault line is missing %q:\n%s", want, line)
		}
	}
}

// TestFaultLineNamesTheAccountAndMethod pins the two fields that come from the
// context rather than the call site — the ones a refactor of the dispatcher or
// the caller plumbing would silently drop.
func TestFaultLineNamesTheAccountAndMethod(t *testing.T) {
	f, d, buf := captureFaults()
	f.writeErr = errors.New("some unclassified failure")

	ctx := jmap.WithMethod(callerCtx(), "Email/set")
	if _, merr := d.handleEmailSet(ctx, json.RawMessage(setArgs(
		`"update":{"`+emailID(10)+`":{"keywords/$seen":true}}`))); merr != nil {
		t.Fatalf("handler returned %v", merr)
	}

	line := buf.String()
	if !strings.Contains(line, "method=Email/set") {
		t.Errorf("the fault line does not name the method:\n%s", line)
	}
	if want := fmt.Sprintf("accountId=%d", testAccountID); !strings.Contains(line, want) {
		t.Errorf("the fault line does not name the account (%s):\n%s", want, line)
	}
}

// TestClassifiedFailuresAreNotLoggedAsFaults is the other half of the
// invariant. An answer the client can act on — the message is gone, the write
// conflicted, the client hung up — is not a fault. Logging one per click at
// ERROR would bury the faults that matter, which is how a log stops being read
// at all.
func TestClassifiedFailuresAreNotLoggedAsFaults(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"notFound", ErrNotFound},
		{"writeConflict", ErrWriteConflict},
		{"clientHungUp", context.Canceled},
		{"deadline", context.DeadlineExceeded},
		// A sentinel behind a %w chain must still be classified: the switch
		// uses errors.Is, and a refactor to == would both mis-answer the
		// client and start logging noise.
		{"wrappedNotFound", fmtWrap(ErrNotFound)},
		{"wrappedCanceled", fmtWrap(context.Canceled)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, d, buf := captureFaults()
			f.writeErr = tc.err

			callGet(t, d.handleEmailSet, setArgs(
				`"update":{"`+emailID(10)+`":{"keywords/$seen":true}}`))

			if buf.Len() != 0 {
				t.Errorf("a classified %s was logged as an unclassified fault:\n%s", tc.name, buf.String())
			}
		})
	}
}

// TestFaultLoggingSurvivesANilLogger pins the fallback. A Deps built without a
// logger must still be AUDIBLE — silence is the defect, so it can never be the
// default for a wiring that forgets the field.
func TestFaultLoggingSurvivesANilLogger(t *testing.T) {
	f, d := setFixture()
	d.Log = nil
	f.writeErr = errors.New("unclassified")

	// The fallback is slog.Default(), so the assertion is that nothing panics
	// and the wire answer is still the blind one: a nil logger must never be
	// allowed to change behavior, only the destination of the line.
	resp := callGet(t, d.handleEmailSet, setArgs(
		`"update":{"`+emailID(10)+`":{"keywords/$seen":true}}`))
	if setErrorOf(t, resp, "notUpdated", emailID(10))["type"] != "serverFail" {
		t.Fatal("a nil logger changed the answer")
	}
	if d.faultLogger() == nil {
		t.Fatal("faultLogger() must never return nil")
	}
}

// TestServerFailCarriesItsCauseForTheDispatcher pins the method-level half.
// serverFail() keeps the cause off the wire and hands it to the dispatcher,
// which logs it — the behavior its comment used to merely claim.
func TestServerFailCarriesItsCauseForTheDispatcher(t *testing.T) {
	cause := errors.New(`pq: relation "message_state" does not exist`)

	merr := serverFail("reading email state", cause)
	if merr.Code != jmap.CodeServerFail {
		t.Fatalf("code = %v, want serverFail", merr.Code)
	}
	if !errors.Is(merr.Cause(), cause) {
		t.Fatal("serverFail dropped the cause; the dispatcher has nothing to log")
	}
	// It must not reach the wire.
	raw := merr.Invocation("c0").Args
	if strings.Contains(string(raw), "message_state") {
		t.Errorf("the cause leaked onto the wire: %s", raw)
	}

	// A canceled request is not a fault and carries no cause to log.
	gone := serverFail("reading email state", context.Canceled)
	if gone.Code != jmap.CodeServerUnavailable {
		t.Errorf("a canceled request became %v, want serverUnavailable", gone.Code)
	}
	if gone.Cause() != nil {
		t.Error("a canceled request must not be logged as a fault")
	}
}

// fmtWrap wraps an error the way the write path's %w chains do.
func fmtWrap(err error) error { return errWrap{err} }

type errWrap struct{ err error }

func (e errWrap) Error() string { return "adding flags: " + e.err.Error() }
func (e errWrap) Unwrap() error { return e.err }

func asString(v any) string {
	s, _ := v.(string)
	return s
}

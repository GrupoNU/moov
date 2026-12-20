package jmaphttp

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GrupoNU/moov/internal/branding"
	"github.com/GrupoNU/moov/internal/store"
)

// Tests for the host binding (hostbinding.go): each mail domain has exactly
// one door. The cast:
//
//	mail.acme.example   declares acme.example   → ana@acme.example
//	mail.other.example  declares other.example  → bob@other.example
//	demo.example        declares nothing        → user@example.com (unclaimed)

const (
	hbAcmeHost  = "mail.acme.example"
	hbOtherHost = "mail.other.example"
	hbDemoHost  = "demo.example"
	hbAna       = "ana@acme.example"
	hbBob       = "bob@other.example"
)

// wrongHostMetrics is a RequestRecorder that also counts wrong-host refusals.
type wrongHostMetrics struct {
	mu      sync.Mutex
	reasons map[string]int
}

func (m *wrongHostMetrics) ObserveHTTP(string, int, time.Duration) {}

func (m *wrongHostMetrics) IncWrongHost(reason string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.reasons == nil {
		m.reasons = map[string]int{}
	}
	m.reasons[reason]++
}

func (m *wrongHostMetrics) count(reason string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.reasons[reason]
}

func writeBrandFile(t *testing.T, root, host string, f branding.File) {
	t.Helper()
	d, err := branding.HostDir(root, host)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write(f); err != nil {
		t.Fatal(err)
	}
}

type hbFixture struct {
	s       *Server
	root    string
	metrics *wrongHostMetrics
	logs    *bytes.Buffer
	v       *fakeValidator
}

// newHostBindingServer builds a server whose branding root binds the cast
// above. bind=false writes the same brands WITHOUT domains (rule 4).
func newHostBindingServer(t *testing.T, bind bool, extra ...func(*Config)) *hbFixture {
	t.Helper()
	root := t.TempDir()
	acme, other := branding.File{Name: "Acme"}, branding.File{Name: "Other"}
	if bind {
		acme.Domains = []string{"acme.example"}
		other.Domains = []string{"other.example"}
	}
	writeBrandFile(t, root, hbAcmeHost, acme)
	writeBrandFile(t, root, hbOtherHost, other)
	writeBrandFile(t, root, hbDemoHost, branding.File{Name: "Demo"})

	fx := &hbFixture{root: root, metrics: &wrongHostMetrics{}, logs: &bytes.Buffer{}}
	s, v, d, _ := newTestServer(t, func(c *Config) {
		c.BrandingDir = root
		c.Metrics = fx.metrics
		c.Logger = slog.New(slog.NewTextHandler(fx.logs, nil))
		for _, f := range extra {
			f(c)
		}
	})
	v.valid[hbAna] = testPassword
	v.valid[hbBob] = testPassword
	d.put(store.Account{ID: 8, Email: hbAna, State: store.AccountActive})
	d.put(store.Account{ID: 9, Email: hbBob, State: store.AccountActive})
	fx.s, fx.v = s, v
	return fx
}

func (fx *hbFixture) req(method, path, host, user, pass, body string) *httptest.ResponseRecorder {
	var r *http.Request
	if body != "" {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	} else {
		r = httptest.NewRequest(method, path, nil)
	}
	r.Host = host
	if user != "" {
		r.SetBasicAuth(user, pass)
	}
	w := httptest.NewRecorder()
	fx.s.Handler().ServeHTTP(w, r)
	return w
}

type wrongHostBody struct {
	Type   string `json:"type"`
	Status int    `json:"status"`
	Code   string `json:"code"`
	Origin string `json:"origin"`
}

// assertWrongHost pins the 403 and the origin it names ("" = no origin field).
func assertWrongHost(t *testing.T, w *httptest.ResponseRecorder, origin, what string) {
	t.Helper()
	if w.Code != http.StatusForbidden {
		t.Fatalf("%s: status = %d, want 403\n%s", what, w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); ct != problemContentType {
		t.Errorf("%s: Content-Type = %q", what, ct)
	}
	var b wrongHostBody
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	if b.Code != wrongHostCode || b.Status != http.StatusForbidden || b.Type != "about:blank" {
		t.Errorf("%s: body = %s", what, w.Body.String())
	}
	if b.Origin != origin {
		t.Errorf("%s: origin = %q, want %q", what, b.Origin, origin)
	}
	if origin == "" && strings.Contains(w.Body.String(), `"origin"`) {
		t.Errorf("%s: an origin field was sent where none applies: %s", what, w.Body.String())
	}
}

// The Session advertises the door the caller came through when that door
// declares domains: a configured external URL names one host, and on every
// other declared host it would send JMAP clients that honor apiUrl to a door
// that refuses their mailbox. Found against production on 2026-12-19, where a
// CorpPass delegated session on mail.<events> was told apiUrl=https://<demo>/…
func TestSessionAdvertisesTheDeclaredHost(t *testing.T) {
	for _, tc := range []struct {
		name       string
		bind       bool
		host, user string
		wantPrefix string
	}{
		{"declared host", true, hbAcmeHost, hbAna, "https://mail.acme.example/moov/"},
		{"generic host", true, hbDemoHost, "user@example.com", "https://demo.example/moov/"},
		{"nothing bound: configuration as before", false, hbAcmeHost, hbAna, "https://demo.example/moov/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newHostBindingServer(t, tc.bind, func(c *Config) { c.BaseURL = "https://demo.example/moov" })
			w := fx.req(http.MethodGet, PathWellKnown, tc.host, tc.user, testPassword, "")
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d\n%s", w.Code, w.Body.String())
			}
			var sess struct {
				APIURL, DownloadURL, UploadURL, EventSourceURL string
			}
			if err := json.Unmarshal(w.Body.Bytes(), &sess); err != nil {
				t.Fatal(err)
			}
			for name, u := range map[string]string{
				"apiUrl": sess.APIURL, "downloadUrl": sess.DownloadURL,
				"uploadUrl": sess.UploadURL, "eventSourceUrl": sess.EventSourceURL,
			} {
				if !strings.HasPrefix(u, tc.wantPrefix) {
					t.Errorf("%s = %q, want prefix %q", name, u, tc.wantPrefix)
				}
			}
		})
	}
}

// Rule 4: brands exist but no host declares domains → exactly as before.
func TestHostBindingUnboundIsBackwardCompatible(t *testing.T) {
	fx := newHostBindingServer(t, false)
	for _, host := range []string{hbAcmeHost, hbOtherHost, hbDemoHost, "unknown.example"} {
		for _, user := range []string{hbAna, hbBob, "user@example.com"} {
			if w := fx.req(http.MethodGet, PathWellKnown, host, user, testPassword, ""); w.Code != http.StatusOK {
				t.Errorf("%s on %s = %d, want 200 (no binding anywhere)", user, host, w.Code)
			}
		}
	}
	// And with no branding directory at all.
	s, _, _, _ := newTestServer(t, nil)
	if w := doReq(s, http.MethodGet, PathWellKnown, "", true, nil); w.Code != http.StatusOK {
		t.Fatalf("no branding dir: %d", w.Code)
	}
}

// Rules 2 and 3, with the origin each refusal names.
func TestHostBindingRulesAtLogin(t *testing.T) {
	fx := newHostBindingServer(t, true)
	cases := []struct {
		host, user string
		ok         bool
		origin     string
	}{
		{hbAcmeHost, hbAna, true, ""},
		{hbOtherHost, hbBob, true, ""},
		{hbDemoHost, "user@example.com", true, ""},
		{"unconfigured.example", "user@example.com", true, ""},
		// Rule 2: a bound host refuses everyone else.
		{hbAcmeHost, hbBob, false, "https://" + hbOtherHost},
		{hbAcmeHost, "user@example.com", false, ""},
		// Rule 3: a generic host refuses claimed domains.
		{hbDemoHost, hbAna, false, "https://" + hbAcmeHost},
		{"unconfigured.example", hbBob, false, "https://" + hbOtherHost},
	}
	for _, c := range cases {
		w := fx.req(http.MethodGet, PathWellKnown, c.host, c.user, testPassword, "")
		what := c.user + " on " + c.host
		if c.ok {
			if w.Code != http.StatusOK {
				t.Errorf("%s = %d, want 200\n%s", what, w.Code, w.Body.String())
			}
			continue
		}
		assertWrongHost(t, w, c.origin, what)
	}
}

// Credentials first: a bad password or an unprovisioned mailbox on the wrong
// host gets today's 401, never the 403 that would reveal the mapping.
func TestHostBindingNeverAnswersBeforeCredentials(t *testing.T) {
	fx := newHostBindingServer(t, true)
	for _, c := range []struct{ user, pass string }{
		{hbAna, "wrong-password"},
		{"ghost@acme.example", testPassword},
	} {
		w := fx.req(http.MethodGet, PathWellKnown, hbDemoHost, c.user, c.pass, "")
		if w.Code != http.StatusUnauthorized || w.Header().Get("WWW-Authenticate") == "" {
			t.Errorf("%s/%s on the wrong host = %d, want today's 401 challenge", c.user, c.pass, w.Code)
		}
		if strings.Contains(w.Body.String(), wrongHostCode) || strings.Contains(w.Body.String(), "origin") {
			t.Errorf("an unauthenticated probe learned the binding: %s", w.Body.String())
		}
	}
	// Anonymous: the ordinary challenge.
	if w := fx.req(http.MethodGet, PathWellKnown, hbDemoHost, "", "", ""); w.Code != http.StatusUnauthorized {
		t.Errorf("anonymous = %d, want 401", w.Code)
	}
	if fx.metrics.count(branding.RefusalOtherHost) != 0 {
		t.Error("an unauthenticated request was counted as a wrong-host refusal")
	}
}

// Every authenticated route in the table refuses the wrong host — the table,
// not a hand-picked list, so a route added later is covered or fails here.
func TestHostBindingEveryAuthenticatedRouteRefusesTheWrongHost(t *testing.T) {
	fx := newHostBindingServer(t, true)
	// Ana is a brand admin of her own host, so the admin routes get past
	// their authorizer on the right host (the comparison below).
	d, _ := branding.HostDir(fx.root, hbAcmeHost)
	f, _ := d.Read()
	_, _ = f.Grant(hbAna)
	if _, err := d.Write(f); err != nil {
		t.Fatal(err)
	}
	fx.s.branding.invalidate(hbAcmeHost)

	checked := 0
	for _, rt := range fx.s.routes() {
		if rt.public || rt.serviceScope != "" {
			continue // anonymous by design, or the service-account class
		}
		path := strings.NewReplacer("{accountId}", "a8", "{blobId}", "b1", "{name}", "n",
			"{kind}", "logo", "{asset}", "logo").Replace(rt.pattern)
		body := ""
		if rt.method == http.MethodPost || rt.method == http.MethodPut {
			body = "{}"
		}
		w := fx.req(rt.method, path, hbDemoHost, hbAna, testPassword, body)
		assertWrongHost(t, w, "https://"+hbAcmeHost, rt.method+" "+rt.pattern)

		// On her own host the same request is NOT the wrong-host refusal
		// (whatever else the handler thinks of the empty body).
		right := fx.req(rt.method, path, hbAcmeHost, hbAna, testPassword, body)
		if strings.Contains(right.Body.String(), wrongHostCode) {
			t.Errorf("%s %s: refused on the RIGHT host: %s", rt.method, rt.pattern, right.Body.String())
		}
		checked++
	}
	if checked < 10 {
		t.Fatalf("only %d authenticated routes checked; the route table changed shape", checked)
	}
}

// A query-string token minted on the right host is refused on the wrong one.
func TestHostBindingRefusesTokensOnTheWrongHost(t *testing.T) {
	fx := newHostBindingServer(t, true)
	w := fx.req(http.MethodPost, PathToken, hbAcmeHost, hbAna, testPassword, `{"scopes":["push","blob"]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("mint: %d %s", w.Code, w.Body.String())
	}
	var resp mintResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	for _, rt := range fx.s.routes() {
		if rt.tokenScope == "" {
			continue
		}
		path := strings.NewReplacer("{accountId}", "a8", "{blobId}", "b1", "{name}", "n").Replace(rt.pattern)
		tok := resp.Tokens[string(rt.tokenScope)].Token
		wrong := fx.req(rt.method, path+"?"+TokenQueryParam+"="+tok, hbDemoHost, "", "", "")
		assertWrongHost(t, wrong, "https://"+hbAcmeHost, "token "+rt.pattern)
	}
}

// A session obtained before the binding existed stops working on its next
// request, without a restart: the admin write path invalidates, and the TTL
// covers the CLI.
func TestHostBindingAppliesToEarlierSessions(t *testing.T) {
	fx := newHostBindingServer(t, false)
	if w := fx.req(http.MethodGet, PathWellKnown, hbDemoHost, hbAna, testPassword, ""); w.Code != http.StatusOK {
		t.Fatalf("before binding: %d", w.Code)
	}
	writeBrandFile(t, fx.root, hbAcmeHost, branding.File{Name: "Acme", Domains: []string{"acme.example"}})
	fx.s.branding.invalidate(hbAcmeHost)
	calls := fx.v.callCount()
	w := fx.req(http.MethodGet, PathWellKnown, hbDemoHost, hbAna, testPassword, "")
	assertWrongHost(t, w, "https://"+hbAcmeHost, "the cached session after binding")
	if fx.v.callCount() != calls {
		t.Error("the cached credential was re-validated; the refusal should ride the cache")
	}
}

// The CLI path has no invalidation hook: the binding reaches authentication
// after the branding TTL, like every other branding change.
func TestHostBindingFollowsTheCacheTTL(t *testing.T) {
	fx := newHostBindingServer(t, false)
	clock := newFakeClock()
	fx.s.branding.now = clock.Now
	if w := fx.req(http.MethodGet, PathWellKnown, hbDemoHost, hbAna, testPassword, ""); w.Code != http.StatusOK {
		t.Fatalf("before: %d", w.Code)
	}
	writeBrandFile(t, fx.root, hbAcmeHost, branding.File{Name: "Acme", Domains: []string{"acme.example"}})
	if w := fx.req(http.MethodGet, PathWellKnown, hbDemoHost, hbAna, testPassword, ""); w.Code != http.StatusOK {
		t.Fatalf("within the TTL: %d (the cache should still hold)", w.Code)
	}
	clock.Advance(brandingCacheTTL + time.Second)
	assertWrongHost(t, fx.req(http.MethodGet, PathWellKnown, hbDemoHost, hbAna, testPassword, ""),
		"https://"+hbAcmeHost, "after the TTL")
}

// A domain two hosts claim (hand-edited files) is refused everywhere and
// logged at ERROR naming both hosts.
func TestHostBindingConflictFailsClosedAndLogs(t *testing.T) {
	fx := newHostBindingServer(t, true)
	other := filepath.Join(fx.root, hbOtherHost, branding.ConfigFile)
	if err := os.WriteFile(other, []byte(`{"name":"Other","domains":["other.example","acme.example"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	fx.s.branding.invalidate(hbOtherHost)
	for _, host := range []string{hbAcmeHost, hbOtherHost, hbDemoHost} {
		assertWrongHost(t, fx.req(http.MethodGet, PathWellKnown, host, hbAna, testPassword, ""), "",
			"conflicted domain on "+host)
	}
	logs := fx.logs.String()
	if !strings.Contains(logs, "level=ERROR") || !strings.Contains(logs, hbAcmeHost+","+hbOtherHost) {
		t.Fatalf("the conflict was not logged at ERROR naming both hosts:\n%s", logs)
	}
	if fx.metrics.count(branding.RefusalConflict) != 3 {
		t.Errorf("conflict refusals counted = %d, want 3", fx.metrics.count(branding.RefusalConflict))
	}
}

func TestHostBindingCountsRefusalsByReason(t *testing.T) {
	fx := newHostBindingServer(t, true)
	fx.req(http.MethodGet, PathWellKnown, hbDemoHost, hbAna, testPassword, "")
	fx.req(http.MethodGet, PathWellKnown, hbAcmeHost, hbBob, testPassword, "")
	fx.req(http.MethodGet, PathWellKnown, hbAcmeHost, "user@example.com", testPassword, "")
	fx.req(http.MethodGet, PathWellKnown, hbAcmeHost, hbAna, testPassword, "") // admitted
	if got := fx.metrics.count(branding.RefusalOtherHost); got != 2 {
		t.Errorf("other_host = %d, want 2", got)
	}
	if got := fx.metrics.count(branding.RefusalUnbound); got != 1 {
		t.Errorf("unbound = %d, want 1", got)
	}
}

// The brand panel cannot move the binding: `domains` is refused with the
// panel's field-error vocabulary and nothing is written.
func TestBrandAdminRefusesDomains(t *testing.T) {
	s, root, _ := brandAdminServer(t, true, nil)
	for _, body := range []string{`{"domains":["example.com"]}`, `{"name":"X","domains":[]}`, `{"domains":null}`} {
		w := putBrand(s, body)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400", body, w.Code)
		}
		if fe := fieldError(t, w); fe.Field != "domains" || fe.Reason == "" {
			t.Fatalf("%s: field error = %+v", body, fe)
		}
	}
	f, err := branding.DirAt(filepath.Join(root, brandHost)).Read()
	if err != nil {
		t.Fatal(err)
	}
	if f.Name != "" || len(f.Domains) != 0 {
		t.Fatalf("a refused patch wrote something: %+v", f)
	}
}

// A brand-panel write keeps the operator's binding.
func TestBrandAdminWritePreservesDomains(t *testing.T) {
	s, root, _ := brandAdminServer(t, true, nil)
	d := branding.DirAt(filepath.Join(root, brandHost))
	f, _ := d.Read()
	f.Domains = []string{"example.com"}
	if _, err := d.Write(f); err != nil {
		t.Fatal(err)
	}
	s.branding.invalidate(brandHost)
	if w := putBrand(s, `{"name":"Acme"}`); w.Code != http.StatusOK {
		t.Fatalf("put: %d %s", w.Code, w.Body.String())
	}
	if w := adminReq(s, http.MethodPost, PathBrandingAdminReset, nil, "", true); w.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", w.Code, w.Body.String())
	}
	f, _ = d.Read()
	if len(f.Domains) != 1 || f.Domains[0] != "example.com" {
		t.Fatalf("the panel dropped the binding: %+v", f)
	}
	// The public document never carries it.
	if w := adminReq(s, http.MethodGet, PathBranding, nil, "", false); strings.Contains(w.Body.String(), "example.com") {
		t.Fatalf("the public document leaks the binding: %s", w.Body.String())
	}
}

// Delegated sessions: the exchange mints only on the owning host, and a
// session minted before the binding stops working (and cannot be renewed).
func TestHostBindingDelegated(t *testing.T) {
	fx := newDelegatedFixture(t, nil)
	before := fx.session(t, tokenSpec{})

	// Bind example.com to the OTHER configured host.
	root := t.TempDir()
	writeBrandFile(t, root, delegatedHostB, branding.File{Domains: []string{"example.com"}})
	fx.s.branding = newBrandingStore(root, discardLogger(), nil)

	assertWrongHost(t, fx.exchange(signToken(t, fx.keys, fx.clock.Now(), tokenSpec{})),
		"https://"+delegatedHostB, "exchange on the wrong host")
	assertWrongHost(t, fx.do(http.MethodGet, PathWellKnown, "", bearer(before.SessionToken)),
		"https://"+delegatedHostB, "an earlier session on the wrong host")
	assertWrongHost(t, fx.do(http.MethodPost, PathDelegatedRenew, "", bearer(before.SessionToken)),
		"https://"+delegatedHostB, "renewal on the wrong host")

	// A bad token on the wrong host is still the single 401: the token is
	// verified before the host is consulted.
	if w := fx.exchange("not-a-token"); w.Code != http.StatusUnauthorized {
		t.Fatalf("bad token = %d, want 401", w.Code)
	}
	// Logout never fails on the user.
	if w := fx.do(http.MethodPost, PathDelegatedLogout, "", bearer(before.SessionToken)); w.Code != http.StatusNoContent {
		t.Fatalf("logout = %d, want 204", w.Code)
	}
}

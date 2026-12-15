package mail

import (
	"strings"
	"testing"

	"github.com/GrupoNU/moov/internal/parser"
)

// Layer 1 of ADR-001 §5 at the point where it matters: the HTML Email/get
// actually hands a client. These tests go through handleEmailGet with a real
// MIME message, so the path under test is the production one — re-parse the
// blob, select the parts §4.6 asks for, sanitize the HTML ones, build the
// EmailBodyValue.

// hostileAlternative is a multipart/alternative whose HTML branch carries the
// classic payloads next to the markup a newsletter really uses, and whose
// plain-text branch carries a literal "<script>" — text a user may legitimately
// have typed, which must reach the client byte for byte.
const hostileAlternative = "From: Alice <alice@example.com>\r\n" +
	"To: Bob <bob@example.com>\r\n" +
	"Subject: Hello\r\n" +
	"Date: Sat, 01 Aug 2026 09:59:00 +0000\r\n" +
	"Message-ID: <m2@example.com>\r\n" +
	"MIME-Version: 1.0\r\n" +
	"Content-Type: multipart/alternative; boundary=\"b1\"\r\n" +
	"\r\n" +
	"--b1\r\n" +
	"Content-Type: text/plain; charset=utf-8\r\n" +
	"\r\n" +
	"Type <script>alert(1)</script> to see the bug.\r\n" +
	"--b1\r\n" +
	"Content-Type: text/html; charset=utf-8\r\n" +
	"\r\n" +
	"<html><head><style>p{background:url(https://evil.example/s)}</style></head><body>" +
	"<script>alert('xss')</script>" +
	"<table width=\"600\" bgcolor=\"#ffffff\" cellpadding=\"0\"><tr><td style=\"padding:12px;color:#333;position:fixed\">" +
	"<p onclick=\"steal()\">Hola</p>" +
	"<a href=\"javascript:alert(1)\">bad link</a> " +
	"<a href=\"https://example.com/offer\">good link</a>" +
	"<img src=\"x\" onerror=\"alert(2)\"><img src=\"https://cdn.example.com/a.png\" width=\"100\"><img src=\"cid:logo@example.com\">" +
	"<svg onload=\"alert(3)\"></svg><iframe src=\"https://evil.example\"></iframe>" +
	"</td></tr></table></body></html>\r\n" +
	"--b1--\r\n"

func hostileAlternativeRow() EmailRow {
	row := sampleEmail(1, "Hello")
	row.Structure = []StructurePart{
		{Index: 0, Parent: -1, MediaType: "multipart/alternative", IsMultipart: true},
		{Index: 1, Parent: 0, MediaType: "text/plain", Charset: "utf-8", Size: 48},
		{Index: 2, Parent: 0, MediaType: "text/html", Charset: "utf-8", Size: 600},
	}
	return row
}

// The parser must index the fixture the way the stored structure above says,
// or the tests below would be asserting on the wrong parts.
func TestHostileAlternativeFixtureShape(t *testing.T) {
	p := parser.ParseBytes([]byte(hostileAlternative), parser.DefaultLimits())
	types := map[int]string{}
	for _, part := range p.Parts {
		types[part.Index] = part.MediaType
	}
	if types[1] != "text/plain" || types[2] != "text/html" {
		t.Fatalf("fixture parts = %v, want 1=text/plain 2=text/html", types)
	}
}

func fetchBodyValues(t *testing.T, d *Deps) map[string]any {
	t.Helper()
	got := callGet(t, d.handleEmailGet,
		`{"accountId":"`+testAccountJMAPID()+`","ids":["`+EncodeEmailID(1)+`"],`+
			`"properties":["id","bodyValues"],"fetchTextBodyValues":true,"fetchHTMLBodyValues":true}`)
	return object(t, firstObject(t, got, 0), "bodyValues")
}

func TestEmailGetServesSanitizedHTML(t *testing.T) {
	f := newFakeReaders()
	f.emails[testAccountID] = []EmailRow{hostileAlternativeRow()}
	f.raw[1] = []byte(hostileAlternative)
	d := f.deps() // SanitizeHTML deliberately unset: the default must be safe.

	bv := fetchBodyValues(t, d)
	html, _ := object(t, bv, "2")["value"].(string)
	if html == "" {
		t.Fatal("the HTML part has no value")
	}

	lower := strings.ToLower(html)
	for _, bad := range []string{
		"<script", "alert", "onclick", "onerror", "onload", "javascript:",
		"<svg", "<iframe", "<style", "evil.example", "position", "steal",
	} {
		if strings.Contains(lower, bad) {
			t.Errorf("served HTML still contains %q:\n%s", bad, html)
		}
	}
	// The newsletter half survives: layout attributes, inline style, links,
	// both image forms the client's pipeline needs, and the text.
	for _, good := range []string{
		`width="600"`, `bgcolor="#ffffff"`, `cellpadding="0"`,
		"padding: 12px", "color: #333",
		"Hola", "bad link", `href="https://example.com/offer"`, "good link",
		`src="https://cdn.example.com/a.png"`, `width="100"`, `src="cid:logo@example.com"`,
	} {
		if !strings.Contains(html, good) {
			t.Errorf("served HTML lost %q:\n%s", good, html)
		}
	}
}

// text/plain is not HTML and is never "sanitized": a client renders it as
// text, and rewriting it would corrupt what the user wrote.
func TestEmailGetLeavesPlainTextUntouched(t *testing.T) {
	f := newFakeReaders()
	f.emails[testAccountID] = []EmailRow{hostileAlternativeRow()}
	f.raw[1] = []byte(hostileAlternative)

	bv := fetchBodyValues(t, f.deps())
	text, _ := object(t, bv, "1")["value"].(string)
	// The CRLF before the boundary belongs to the delimiter (RFC 2046 §5.1.1),
	// so the part's content ends at the period.
	if want := "Type <script>alert(1)</script> to see the bug."; text != want {
		t.Errorf("text/plain value = %q, want it verbatim %q", text, want)
	}
}

// The seam is honored: whatever Deps.SanitizeHTML is, it is what runs, and it
// runs on HTML parts only.
func TestEmailGetUsesTheInstalledSanitizeHook(t *testing.T) {
	f := newFakeReaders()
	f.emails[testAccountID] = []EmailRow{hostileAlternativeRow()}
	f.raw[1] = []byte(hostileAlternative)
	d := f.deps()
	var calls int
	d.SanitizeHTML = func(string) string { calls++; return "<p>hooked</p>" }

	bv := fetchBodyValues(t, d)
	if got, _ := object(t, bv, "2")["value"].(string); got != "<p>hooked</p>" {
		t.Errorf("html value = %q, want the installed hook's output", got)
	}
	if got, _ := object(t, bv, "1")["value"].(string); strings.Contains(got, "hooked") {
		t.Error("the hook ran on the text/plain part")
	}
	if calls != 1 {
		t.Errorf("hook ran %d times, want once (one HTML part)", calls)
	}
}

// A part the STORED structure calls text/html is sanitized even if the
// re-parse disagrees, because the client renders by the type it was told.
func TestEmailGetSanitizesByTheAdvertisedType(t *testing.T) {
	f := newFakeReaders()
	row := hostileAlternativeRow()
	// Pretend the structure stored at sync time labeled the plain part as
	// HTML (a parser change between sync and render).
	row.Structure[1].MediaType = "text/html"
	row.Structure[2].MediaType = "text/plain"
	f.emails[testAccountID] = []EmailRow{row}
	f.raw[1] = []byte(hostileAlternative)

	got := callGet(t, f.deps().handleEmailGet,
		`{"accountId":"`+testAccountJMAPID()+`","ids":["`+EncodeEmailID(1)+`"],`+
			`"properties":["id","bodyValues"],"fetchAllBodyValues":true}`)
	bv := object(t, firstObject(t, got, 0), "bodyValues")
	for _, id := range []string{"1", "2"} {
		v, _ := object(t, bv, id)["value"].(string)
		if strings.Contains(strings.ToLower(v), "<script") {
			t.Errorf("part %s served a <script> although one of the two types called it HTML: %q", id, v)
		}
	}
}

// maxBodyValueBytes budgets the SANITIZED value — what the client receives —
// so the cap holds and isTruncated tells the truth about it.
func TestEmailGetTruncatesTheSanitizedValue(t *testing.T) {
	f := newFakeReaders()
	f.emails[testAccountID] = []EmailRow{hostileAlternativeRow()}
	f.raw[1] = []byte(hostileAlternative)

	got := callGet(t, f.deps().handleEmailGet,
		`{"accountId":"`+testAccountJMAPID()+`","ids":["`+EncodeEmailID(1)+`"],`+
			`"properties":["id","bodyValues"],"fetchHTMLBodyValues":true,"maxBodyValueBytes":40}`)
	part := object(t, object(t, firstObject(t, got, 0), "bodyValues"), "2")
	v, _ := part["value"].(string)
	if len(v) > 40 {
		t.Errorf("value is %d octets, want at most 40", len(v))
	}
	if part["isTruncated"] != true {
		t.Error("isTruncated must be true")
	}
	full, _ := object(t, fetchBodyValues(t, f.deps()), "2")["value"].(string)
	if !strings.HasPrefix(full, v) {
		t.Errorf("the truncated value %q is not a prefix of the sanitized value %q", v, full)
	}
	if strings.Contains(strings.ToLower(v), "<style") || strings.Contains(strings.ToLower(v), "<html") {
		t.Errorf("the truncated value was cut from the raw HTML, not the sanitized one: %q", v)
	}
}

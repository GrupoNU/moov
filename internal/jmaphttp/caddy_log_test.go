package jmaphttp

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// queryCapabilities is every query parameter whose VALUE is an access
// capability somewhere in moovd: whoever reads it off a log line holds the
// access it grants. A new one belongs here in the same change that introduces
// it, and the test below then forces the public edge to redact it.
var queryCapabilities = map[string]string{
	TokenQueryParam: "push/blob token (token.go), 10-minute TTL", // secret-guard:allow — describes a query parameter, not a secret
	"sig":           "signed mailbox-export URL (admin_accounts_handlers.go handleExportDownload): the whole mailbox for 24 h, no login",
	"token":         "forwarding-verification token (forwarding.go)", // secret-guard:allow — describes a query parameter, not a secret
}

// TestCaddyAccessLogRedactsEveryQueryCapability pins the public edge's access
// log against the code (security audit 2026-12-15, AUTH-5: the export `sig`
// was written to disk in clear because the filter only knew the push/blob
// tokens).
func TestCaddyAccessLogRedactsEveryQueryCapability(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/pilot/Caddyfile.public")
	if err != nil {
		t.Fatalf("reading the public Caddyfile: %v", err)
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")

	block := regexp.MustCompile(`(?s)request>uri query \{\n(.*?)\n\s*\}`).FindStringSubmatch(text)
	if block == nil {
		t.Fatal("the access log has no `request>uri query` filter")
	}
	redacted := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^\s*replace\s+(\S+)\s+REDACTED\s*$`).FindAllStringSubmatch(block[1], -1) {
		redacted[m[1]] = true
	}
	for param, what := range queryCapabilities {
		if !redacted[param] {
			t.Errorf("query parameter %q (%s) reaches the access log unredacted", param, what)
		}
	}
}

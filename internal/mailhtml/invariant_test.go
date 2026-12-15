package mailhtml

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// assertInert is the structural half of every safety assertion in this
// package: it re-parses the sanitizer's OUTPUT with a real HTML5 tree builder
// — the same algorithm the browser runs on it — and checks the live tree
// against the policy, rather than trusting string checks that an entity or a
// parser differential could fool.
//
// It is the policy restated as an invariant:
//
//   - every element is an allowed tag (plus the html/head/body the parser
//     synthesizes around any fragment);
//   - every attribute is on the allowlist, and none is an event handler;
//   - every URL-bearing attribute passes its role's scheme check;
//   - every inline style declaration is an allowed property with a value the
//     CSS grammar accepts;
//   - there are no comments (the policy emits none) and no foreign content.
//
// The same function is the oracle of FuzzSanitize, so the fuzzer hunts for
// any input whose output violates the policy — not merely for panics.
func assertInert(t testing.TB, out string) {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(out))
	if err != nil {
		t.Fatalf("re-parsing the sanitized output failed: %v", err)
	}
	if v := policyViolation(doc); v != "" {
		t.Fatalf("sanitized output violates the policy: %s\noutput: %q", v, out)
	}
}

var (
	allowedTagSet  = toSet(AllowedTags)
	allowedAttrSet = toSet(AllowedAttributes)
	allowedCSSSet  = toSet(AllowedCSSProperties)
)

func toSet(list []string) map[string]bool {
	m := make(map[string]bool, len(list))
	for _, s := range list {
		m[s] = true
	}
	return m
}

// policyViolation walks a parsed tree and returns a description of the first
// violation, or "".
func policyViolation(n *html.Node) string {
	switch n.Type {
	case html.CommentNode:
		return "a comment survived: " + n.Data
	case html.ElementNode:
		if n.Namespace != "" {
			return "foreign content survived: " + n.Namespace + ":" + n.Data
		}
		if !allowedTagSet[n.Data] && n.Data != "html" && n.Data != "head" && n.Data != "body" {
			return "disallowed element <" + n.Data + ">"
		}
		if (n.Data == "html" || n.Data == "head" || n.Data == "body") && len(n.Attr) > 0 {
			return "the synthesized <" + n.Data + "> carries attributes, so the input supplied it"
		}
		for _, a := range n.Attr {
			if v := attributeViolation(n.Data, a); v != "" {
				return v
			}
		}
	default:
		// Text is escaped by construction and is what the policy preserves;
		// the document and doctype nodes are the parser's own scaffolding.
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if v := policyViolation(c); v != "" {
			return v
		}
	}
	return ""
}

func attributeViolation(tag string, a html.Attribute) string {
	key := strings.ToLower(a.Key)
	where := "<" + tag + " " + key + "=" + a.Val + ">"
	if a.Namespace != "" {
		return "namespaced attribute " + where
	}
	if strings.HasPrefix(key, "on") {
		return "event handler " + where
	}
	if !allowedAttrSet[key] {
		return "disallowed attribute " + where
	}
	switch key {
	case "href":
		if tag != "a" || !hrefPattern.MatchString(a.Val) {
			return "unsafe href " + where
		}
	case "src":
		if tag != "img" || !srcPattern.MatchString(a.Val) {
			return "unsafe src " + where
		}
	case "cite":
		if !citePattern.MatchString(a.Val) {
			return "unsafe cite " + where
		}
	case "style":
		for _, decl := range strings.Split(a.Val, ";") {
			if strings.TrimSpace(decl) == "" {
				continue
			}
			prop, val, ok := strings.Cut(decl, ":")
			if !ok {
				return "malformed style declaration " + where
			}
			prop = strings.ToLower(strings.TrimSpace(prop))
			if !allowedCSSSet[prop] {
				return "disallowed CSS property " + prop + " in " + where
			}
			if !cssValueAllowed(strings.TrimSpace(val)) {
				return "disallowed CSS value in " + where
			}
		}
	}
	return ""
}

package mailhtml

import (
	"bytes"
	"strings"

	"golang.org/x/net/html"
)

// Inline CSS — stage 2 of Sanitize.
//
// # Why this is not bluemonday's AllowStyles
//
// bluemonday can filter style attributes itself (AllowStyles + a value
// handler). That path was built, measured, and rejected for three reasons:
//
//  1. Cost. bluemonday parses every style attribute with douceur over the
//     regex-driven gorilla/css scanner, and that path was the majority of the
//     sanitizer's CPU: 54% cumulative in sanitizeStyles on the newsletter
//     fixture's profile (regexp backtracking under douceur the bulk of it),
//     and on the 500 KB newsletter removing it cut the time from 336 ms to
//     73 ms on the same loaded machine (~150 ms vs ~35 ms quiet) — the CSS
//     path alone broke rule 1's 100 ms bar. This stage is a split-and-check
//     plus one extra pass of x/net/html's tokenizer over output that is
//     already clean.
//  2. Grammar. The client's sanitizeStyleValue (web/src/mail/html/policy.ts)
//     is a deliberately primitive grammar whose safety argument is stated in
//     full there: with quotes, backslashes and comments refused, splitting on
//     ";" and cutting at ":" agrees with a real CSS tokenizer on every value it
//     accepts. bluemonday's path is a different grammar — it decodes CSS hex
//     escapes before judging a value, normalizes vendor prefixes, and drops
//     "!important" from what it re-emits. A different grammar in each layer is
//     two policies to reason about; the same grammar in both is one policy,
//     checked twice, which is what "mirror" means (doc.go).
//  3. Fidelity. Re-emitting without "!important" silently changes a cascade
//     the client would have kept.
//
// # Why a second tokenizer pass is sound
//
// filterStyles runs on bluemonday's OUTPUT, never on the raw message: every
// element in it is already on the allowlist, every attribute value is already
// escaped, there are no comments and no raw-text elements. Tokenizing that
// string again is unambiguous — and the tokenizer is the same x/net/html one
// bluemonday used to produce it. Tokens without a style attribute are copied
// byte for byte (Raw); a tag that has one is rebuilt with Token().String(),
// which is exactly how bluemonday serialized it in the first place.

// maxStyleAttributeLength mirrors MAX_STYLE_ATTRIBUTE_LENGTH in policy.ts and
// is counted the way JavaScript counts String.length — in UTF-16 code units —
// so the two layers agree on where the cap falls.
const maxStyleAttributeLength = 4096

// allowedCSSFunctions mirrors EMAIL_ALLOWED_CSS_FUNCTIONS: color and math
// notations, nothing that names a resource.
var allowedCSSFunctions = map[string]bool{
	"rgb": true, "rgba": true, "hsl": true, "hsla": true,
	"calc": true, "clamp": true, "min": true, "max": true,
}

var allowedCSSProperty = func() map[string]bool {
	m := make(map[string]bool, len(AllowedCSSProperties))
	for _, p := range AllowedCSSProperties {
		m[p] = true
	}
	return m
}()

// sanitizeStyle is sanitizeStyleValue from policy.ts, line for line: it
// returns the surviving declarations as "prop: value; prop: value", or "" when
// nothing survives (the caller then drops the attribute).
func sanitizeStyle(style string) string {
	if utf16Len(style) > maxStyleAttributeLength {
		return ""
	}
	var kept []string
	for _, decl := range strings.Split(style, ";") {
		colon := strings.IndexByte(decl, ':')
		if colon <= 0 {
			continue
		}
		prop := strings.ToLower(strings.TrimSpace(decl[:colon]))
		value := strings.TrimSpace(decl[colon+1:])
		if prop == "" || value == "" || !allowedCSSProperty[prop] {
			continue
		}
		if !cssValueAllowed(value) {
			continue
		}
		kept = append(kept, prop+": "+value)
	}
	return strings.Join(kept, "; ")
}

// cssValueAllowed is the value half of sanitizeStyleValue.
//
//   - control characters (tab and newline included) — the classic way to split
//     a keyword past a substring check;
//   - quotes and backslashes — escape smuggling ("\75rl(" is "url(");
//   - angle brackets — markup re-entry; "@" — at-rule smuggling;
//   - comments — a keyword split as "ur/**/l(";
//   - every "(" must be introduced by an allowlisted function name and the
//     parens must balance. That one rule refuses url(, expression(,
//     image-set(, attr(, var(, element(, paint( and every notation not yet
//     invented.
func cssValueAllowed(value string) bool {
	if value == "" {
		return false
	}
	if strings.ContainsFunc(value, isControl) || strings.ContainsAny(value, "\"'<>\\@") {
		return false
	}
	if strings.Contains(value, "/*") || strings.Contains(value, "*/") {
		return false
	}
	opens := 0
	for i := 0; i < len(value); i++ {
		switch value[i] {
		case ')':
			opens--
		case '(':
			opens++
			// The function name is the maximal run of [a-zA-Z-] right before
			// the paren — the same token policy.ts's /([a-zA-Z-]+)\(/g finds.
			j := i
			for j > 0 && isCSSNameByte(value[j-1]) {
				j--
			}
			if j == i || !allowedCSSFunctions[strings.ToLower(value[j:i])] {
				return false
			}
		}
	}
	// policy.ts compares the COUNT of "(" with the count of ")", so a value
	// like ")rgb(" balances there too; this sum is the same comparison.
	return opens == 0
}

func isCSSNameByte(c byte) bool {
	return c == '-' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// isControl reports the C0/C1 control characters, matching policy.ts's
// /[\u0000-\u001f\u007f-\u009f]/.
func isControl(r rune) bool {
	return r < 0x20 || (r >= 0x7f && r <= 0x9f)
}

// utf16Len is JavaScript's String.length for s: one unit per BMP rune, two
// for a rune outside it.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

var styleAttrMarker = []byte("style=")

// filterStyles rewrites every style attribute in already-sanitized markup
// through sanitizeStyle, dropping the attribute when nothing survives. See the
// file comment for why a second tokenizer pass over bluemonday's output is
// sound.
func filterStyles(s string) string {
	if !strings.Contains(s, "style=") {
		return s
	}
	z := html.NewTokenizer(strings.NewReader(s))
	var b strings.Builder
	b.Grow(len(s))
	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			// io.EOF, or a tokenizer error on input bluemonday itself just
			// produced; either way everything before it has been written.
			return b.String()
		case html.StartTagToken, html.SelfClosingTagToken:
			raw := z.Raw()
			if !bytes.Contains(raw, styleAttrMarker) {
				b.Write(raw)
				continue
			}
			tok := z.Token()
			attrs := tok.Attr[:0]
			for _, a := range tok.Attr {
				if a.Key == "style" {
					a.Val = sanitizeStyle(a.Val)
					if a.Val == "" {
						continue
					}
				}
				attrs = append(attrs, a)
			}
			tok.Attr = attrs
			b.WriteString(tok.String())
		default:
			b.Write(z.Raw())
		}
	}
}

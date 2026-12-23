package mailhtml

import (
	"regexp"

	"github.com/microcosm-cc/bluemonday"
)

// Sanitize returns the markup of one text/html body part under the email
// policy. It has the parser.SanitizeHook signature.
//
// It runs in two stages, both mandatory:
//
//  1. bluemonday applies the structural policy — elements, attributes, URL
//     schemes, skipped subtrees, comments — and emits style attributes
//     escaped but otherwise as authored;
//  2. filterStyles re-tokenizes that already-sanitized output and rewrites
//     every style attribute through the CSS grammar (css.go).
//
// Why inline CSS is not left to bluemonday is in css.go; in short, its CSS path
// costs ~80% of the total and is not the client's grammar.
//
// It never fails: bluemonday's contract is to return a clean string for any
// input, and on the one error it can report (a tokenizer failure other than
// EOF) it returns what it had written so far, which is clean by construction.
// The policy is built once and is safe for concurrent use.
func Sanitize(html string) string {
	if html == "" {
		return ""
	}
	return filterStyles(emailPolicy.Sanitize(html))
}

// AllowedTags is EMAIL_ALLOWED_TAGS from packages/core/src/mail/html/policy.ts —
// text structure, emphasis, links, images, lists and tables. Every refusal is
// argued there, tag by tag; the short version: no script, no style/link/meta/
// base, no forms, no nested browsing contexts, no media elements, and no
// foreign content (svg, math), where most mutation-XSS of the last decade
// lived.
var AllowedTags = []string{
	"a", "abbr", "acronym", "address", "article", "aside",
	"b", "bdi", "bdo", "big", "blockquote", "br",
	"caption", "center", "cite", "code", "col", "colgroup",
	"dd", "del", "dfn", "div", "dl", "dt",
	"em", "figcaption", "figure", "font", "footer",
	"h1", "h2", "h3", "h4", "h5", "h6", "header", "hr",
	"i", "img", "ins", "kbd", "li", "main", "mark", "nav",
	"ol", "p", "pre", "q", "s", "samp", "section", "small",
	"span", "strike", "strong", "sub", "sup",
	"table", "tbody", "td", "tfoot", "th", "thead", "time", "tr", "tt",
	"u", "ul", "var", "wbr",
}

// AllowedAttributes is EMAIL_ALLOWED_ATTRIBUTES from policy.ts: the
// presentational dialect of email (bgcolor, align, cellpadding...), none of
// which can fetch, execute or address the containing document.
//
// The four that CAN carry capability are not granted as plain attributes:
// href, src and cite are granted per element with a scheme check (the
// patterns below), and style is rewritten by the CSS grammar (css.go).
// id, class and name are absent in both layers: DOM-clobbering handles, and
// class is dead weight once stylesheets are stripped.
var AllowedAttributes = []string{
	"abbr", "align", "alt", "axis", "bgcolor", "border",
	"cellpadding", "cellspacing", "char", "charoff", "cite",
	"color", "colspan", "datetime", "dir", "face",
	"headers", "height", "href", "hspace", "lang", "nowrap",
	"reversed", "rowspan", "scope", "size", "span", "src", "start",
	"style", "summary", "title", "type", "valign", "value", "vspace", "width",
}

// AllowedCSSProperties is EMAIL_ALLOWED_CSS_PROPERTIES from policy.ts:
// typography, color, box model and tables. Absent on purpose: every property
// whose value fetches (background-image, list-style-image, content, cursor,
// mask, filter, border-image), overlay primitives (position, z-index,
// transform, inset), legacy execution (behavior, -moz-binding) and motion.
// The url() form of the `background` shorthand dies on the value grammar.
var AllowedCSSProperties = []string{
	"background", "background-color",
	"border", "border-bottom", "border-bottom-color", "border-bottom-style",
	"border-bottom-width", "border-collapse", "border-color", "border-left",
	"border-left-color", "border-left-style", "border-left-width",
	"border-radius", "border-right", "border-right-color", "border-right-style",
	"border-right-width", "border-spacing", "border-style", "border-top",
	"border-top-color", "border-top-style", "border-top-width", "border-width",
	"box-sizing", "caption-side", "clear", "color", "direction", "display",
	"empty-cells", "float", "font", "font-family", "font-size", "font-style",
	"font-variant", "font-weight", "height", "letter-spacing", "line-height",
	"list-style-position", "list-style-type",
	"margin", "margin-bottom", "margin-left", "margin-right", "margin-top",
	"max-height", "max-width", "min-height", "min-width", "opacity",
	"overflow", "overflow-wrap", "overflow-x", "overflow-y",
	"padding", "padding-bottom", "padding-left", "padding-right", "padding-top",
	"table-layout", "text-align", "text-decoration", "text-decoration-color",
	"text-decoration-line", "text-decoration-style", "text-indent",
	"text-transform", "vertical-align", "visibility", "white-space", "width",
	"word-break", "word-spacing",
}

// skippedSubtrees are elements removed WITH their content, on top of
// bluemonday's defaults (script, style, title, iframe, object, noscript,
// noembed, noframes, frameset...). The list is the part of DOMPurify's
// FORBID_CONTENTS that can reach a mail body: the client already drops these
// subtrees whole, so stripping only their TAGS here would turn hidden content
// into visible text — an svg <text>, a <template>'s inert markup, the fallback
// inside <video> — and change what the reader sees.
//
// <head> is deliberately NOT here, although DOMPurify lists it: this sanitizer
// tokenizes rather than tree-builds, so skipping "head content" would swallow
// the whole body of a message that never closes its head — the browser would
// have closed it implicitly and rendered the text. script/style/title inside a
// head are skipped individually anyway, and meta/link are void and refused.
var skippedSubtrees = []string{
	"svg", "math", "template", "audio", "video",
	"xmp", "plaintext", "annotation-xml", "foreignobject",
	"applet", "frame", "noscript", "noembed", "noframes",
}

// The URL rules, per attribute role. These mirror classifyUrl in policy.ts and
// what the client's hook does with each class:
//
//   - a@href: web links, mailto and tel. Everything else — javascript:,
//     vbscript:, data:, cid:, file:, relative URLs, fragments — is refused.
//   - img@src: web images (the client blocks or proxies them), cid: inline
//     parts (the client resolves them), and raster data: images only — never
//     data:image/svg+xml, which has a script grammar.
//   - blockquote/q/del/ins@cite: web URLs only. Never fetched; kept as
//     semantics.
//
// The check is an anchored match on the attribute value AFTER the tokenizer
// has decoded its character references (so "&#x6A;avascript:" is already
// "javascript:" when it is tested). Leading HTML whitespace is permitted
// because browsers strip it too; anything else in front of the scheme —
// including the C0 controls and the tab/newline splices of the classic
// "java\tscript:" bypass — fails the match, because an allowed scheme must
// literally be the first thing the browser's URL parser reads.
//
// bluemonday's own RequireParseableURLs is deliberately NOT enabled: it refuses
// any URL containing a raw space ("https://cdn.example/My Logo.png"), which
// browsers percent-encode and load. That would blank real images and links
// the client would have kept, and the client performs the full WHATWG parse
// anyway. The anchored scheme match is the security property; strict URL
// syntax is not.
var (
	hrefPattern = regexp.MustCompile(`(?i)^[\t\n\f\r ]*(?:https?|mailto|tel):`)
	srcPattern  = regexp.MustCompile(`(?i)^[\t\n\f\r ]*(?:https?:|cid:|data:image/(?:png|jpe?g|gif|webp);)`)
	citePattern = regexp.MustCompile(`(?i)^[\t\n\f\r ]*https?:`)
)

// emailPolicy is built once at init. bluemonday documents a Policy as safe for
// concurrent use once it is no longer being modified.
var emailPolicy = newEmailPolicy()

func newEmailPolicy() *bluemonday.Policy {
	p := bluemonday.NewPolicy()

	p.AllowElements(AllowedTags...)

	// An allowed element that ends up with no surviving attributes is still
	// kept: a <td> or a <font> whose attributes all failed is structure, and
	// bluemonday's default would drop the tag (keeping the text) for every
	// element outside its own short list. img is the exception — an <img>
	// without a src is a box with nothing in it.
	var noAttrs []string
	for _, t := range AllowedTags {
		if t != "img" {
			noAttrs = append(noAttrs, t)
		}
	}
	p.AllowNoAttrs().OnElements(noAttrs...)

	var global []string
	for _, a := range AllowedAttributes {
		switch a {
		case "href", "src", "cite", "style":
			// Granted below, each with its own check.
		default:
			global = append(global, a)
		}
	}
	p.AllowAttrs(global...).Globally()

	p.AllowAttrs("href").Matching(hrefPattern).OnElements("a")
	p.AllowAttrs("src").Matching(srcPattern).OnElements("img")
	p.AllowAttrs("cite").Matching(citePattern).OnElements("blockquote", "q", "del", "ins")

	// style passes this stage escaped but otherwise as authored, and stage 2
	// (filterStyles) rewrites it. No bluemonday style policy is declared on
	// purpose: declaring one would route every style attribute through its
	// own CSS parser, which is both the slow path and a different grammar
	// from the client's (css.go).
	p.AllowAttrs("style").Globally()

	p.SkipElementsContent(skippedSubtrees...)

	// Comments are dropped (bluemonday's default, restated so it is a
	// decision): they carry Outlook's conditional-comment markup, which
	// browsers ignore anyway, and they are a classic mXSS smuggling channel.
	return p
}

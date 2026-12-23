// Package mailhtml is layer 1 of the three-layer HTML defense (ADR-001 §5):
// the server-side sanitizer every text/html body passes through on its way
// out of muud.
//
// # The three layers, and what this one is for
//
//  1. Server (this package) — a bluemonday allowlist policy applied to every
//     text/html bodyValue that Email/get serves.
//  2. Client — DOMPurify under packages/core/src/mail/html/policy.ts, which also runs the
//     remote-image pipeline (proxy signing, cid: resolution).
//  3. Frame — the sanitized string rendered in an iframe whose sandbox grants
//     neither allow-scripts nor allow-same-origin, under a CSP of
//     default-src 'none' (packages/core/src/mail/html/srcdoc.ts).
//
// The layers fail independently. This one exists for two reasons the other two
// cannot cover:
//
//   - A JMAP client that is NOT our PWA (Muu speaks standard JMAP; third-party
//     clients are a stated goal) receives the body with no guarantee that it
//     sanitizes at all. With this layer, no client of muud is ever handed a
//     <script>, an on* handler, or a javascript: URL.
//   - A bypass in DOMPurify or in our hook would otherwise be the whole game.
//     A payload now has to survive two unrelated parsers (x/net/html's
//     tokenizer here, the browser's tree builder there) and two independently
//     written policies, and then a scriptless sandbox.
//
// # The policy MIRRORS the client's, on purpose
//
// The allowlists here are the ones in packages/core/src/mail/html/policy.ts — same tags,
// same attributes, same CSS property list, same CSS value grammar, same URL
// classes. That is a deliberate constraint, not a coincidence to be optimized:
//
//   - If this layer were STRICTER than the client, it would silently degrade
//     rendering (the client cannot restore what the server removed), and the
//     vara is Gmail.
//   - If it were much LOOSER, it would not be a layer.
//
// Mirroring makes the server layer invisible to our own PWA's rendering and a
// real policy for everybody else. TestPolicyMirrorsTheClient pins the lists
// against policy.ts so the two cannot drift silently.
//
// What the server layer deliberately does NOT do is the image pipeline: remote
// http(s) image URLs and cid: references are KEPT, because the client needs
// the original URLs to show "N images hidden", to ask the proxy to sign them on
// opt-in, and to resolve inline parts. Fetch-blocking is the client's and the
// CSP's job; this layer only guarantees that no URL in the output can execute.
//
// # Where it runs, and why there
//
// The parser stores what the sender sent (internal/parser/hook.go explains the
// invariant: a sanitizer bug found later must be fixable by re-rendering, not
// by re-fetching every message). So sanitization happens per render, on the
// way out, in internal/jmap/mail's bodyValuesFor — the one place muud turns a
// stored message into HTML for a client. Sanitize has the parser.SanitizeHook
// signature and is installed through that seam (mail.Deps.SanitizeHTML).
//
// The raw blob download of a text/html part stays byte-exact (JMAP blobs are
// the message's real bytes) and is safe for a different reason: the download
// handler never serves text/html inline (internal/jmap/mail/download.go).
package mailhtml

# @muu/core

Muu's client logic, without a browser. The PWA in [`web/`](../../web/README.md)
runs it today; the mobile app will run the same source. If a rule about mail is
decided on the client — how a query is parsed, who a reply-all goes to, which
HTML is allowed, what a label may be called — it is decided here, once.

The package is private and is not published to npm.

## What is in it

| Path | Contents |
|---|---|
| `api/` | The JMAP client, the scoped-token manager, the error kinds and their messages |
| `mail/` | Mailboxes, threads, labels, preferences, triage, drafts and sending, search grammar and filters, snooze and schedule, the outbox queue, quoting |
| `mail/html/` | The sanitizing policy, the message document and its CSP, quoted-tail split, inline images, height estimate |
| `branding/` | The brand document and the palette derived from its colour, with the WCAG AA guarantee |
| `i18n/` | The Spanish and English tables, and `createTranslation` |
| `keyboard/` | The shortcut table and its resolver |
| `storage.ts` | The two-method store a client provides |
| `testing/` | Fixtures shared by both clients' tests. Not part of the package's code |

What stays with each client: components, the DOM, DOMPurify, IndexedDB, the
service worker, `localStorage`, uploads, and opening the event stream.

## Using it

There is no index file. Import a module by its path:

```ts
import { JmapClient } from "@muu/core/api/jmap";
import { parseSearchQuery } from "@muu/core/mail/searchQuery";
```

`package.json` maps `@muu/core/*` to `src/*.ts`, so consumers compile the
TypeScript source themselves; there is no build step and nothing to rebuild
after an edit.

**From `web/`** it is a linked dependency (`"@muu/core": "file:../packages/core"`),
so `npm ci` in `web/` is enough. npm workspaces are not used, on purpose: a
workspace root would move the lockfile and `node_modules` that the web image,
the audit job and Dependabot rely on, and would hoist the PWA's React 18 next
to the app's React 19.

**From a React Native app** the dependency is declared the same way, and Metro
needs two settings, because Expo's automatic monorepo setup only recognises
workspaces:

```js
config.watchFolders = [path.resolve(__dirname, "../packages/core")];
// Babel's helpers are imported from this package's files, which have no
// node_modules above them to resolve from.
config.resolver.nodeModulesPaths = [path.resolve(__dirname, "node_modules")];
```

Checked on 2026-12-23 with Metro 0.84 and `@react-native/babel-preset` 0.88:
every module bundles, and the bundle compiles with the Hermes compiler that
React Native 0.88 ships.

## What the client provides

Some modules take what they need as an argument:

| Interface | Used for | In `web/` |
|---|---|---|
| `KeyValueStore` (`storage.ts`) | Recent searches, label colours | `localStorage` |
| `HtmlParser` (`mail/html/htmlParser.ts`) | Quoting, HTML to text | `DOMParser` |
| `PushOptions.eventSourceImpl` (`mail/push.ts`) | The JMAP event stream | `EventSource` |
| `JmapClientOptions.baseUrl`, `fetchImpl` | Requests | Same origin, the global `fetch` |

A phone holds several accounts. Give each its own `KeyValueStore`: the keys in
this package are constants.

## What the runtime must provide

The package is written in ES2022 and uses these globals beyond the language.
`env/host.d.ts` declares them with only the members in use, and a test keeps the
file and this table equal.

| Global | Used by | Expo SDK 58 (React Native 0.88, Hermes) |
|---|---|---|
| `AbortController` | The branding request's timeout | React Native |
| `AbortSignal` | Passed through to `fetch` | React Native |
| `Blob` | `JmapClient.downloadBlob` | React Native. The bytes pass through base64; stream attachments to a file instead |
| `RequestInit` | Type only | — |
| `Response` | `api/` | Expo |
| `TextEncoder` | Basic credentials | Hermes |
| `URL` | Links, image sources, advertised endpoints | Expo's own implementation. React Native's without Expo is incomplete: do not use it for `mail/html/policy.ts` |
| `btoa` | Basic credentials, inline images | Hermes |
| `clearTimeout` | Debounce, autosave, token refresh | React Native |
| `fetch` | `api/`, `branding/` | Expo. See below |
| `setTimeout` | Debounce, autosave, token refresh | React Native |

From the language, these are the parts a phone's engine may treat differently:

- **`Intl.DateTimeFormat`, `Intl.NumberFormat`, `localeCompare`,
  `toLocaleString(locale)`, `toLocaleUpperCase`** (`mail/format.ts`, the string
  tables, every name sort). React Native 0.88 builds Hermes with `Intl`, backed
  by the operating system, so output can differ slightly between platforms and
  versions. Hermes itself calls this support partial, leaves it off by default
  and recommends FormatJS polyfills. If a later release drops it, `format.ts`
  throws.
- **`Intl.Segmenter`** (avatar initials): Hermes does not have it. The code
  checks, and falls back to code points; an emoji made of several shows only its
  first part.
- **Regular expressions**: `\p{…}` with the `u` flag is used, and Hermes
  supports it. No lookbehind, named groups or `v` flag.
- **`String.prototype.normalize`**: used to match without accents.

Not used at all: `crypto`, `TextDecoder`, `structuredClone`, streams,
`URLSearchParams`, `DOMException`.

### Two things a phone has to adapt

- **Errors from `fetch`.** The Fetch standard rejects with a `TypeError` when
  the server cannot be reached and with an `AbortError` when the request is
  cancelled, and `apiErrorFromThrown` tells "you are offline" from the rest by
  that. Expo's `fetch` rejects with its own `FetchError` for both. Pass a
  `fetchImpl` that translates it, or being offline shows as an unknown error.
- **Relative URLs.** `/branding`, signed image paths and brand assets are paths
  on the server's origin. A page resolves them by itself; an app has to add the
  account's `baseUrl` (`fetchBranding` takes a full `endpoint`).

Sources: [Expo SDK 58](https://docs.expo.dev/versions/v58.0.0/sdk/expo/),
Hermes' [feature list](https://github.com/facebook/hermes/blob/static_h/doc/Features.md),
[Intl](https://github.com/facebook/hermes/blob/static_h/doc/IntlAPIs.md) and
[RegExp](https://github.com/facebook/hermes/blob/static_h/doc/RegExp.md) notes,
and the sources of `expo` 58.1.5 and `react-native` 0.88.2, all read on
2026-12-23.

## Working on it

```bash
npm ci
npm run typecheck
npm run lint
npm run test
```

"Browser-free" is enforced three ways. `tsconfig.src.json` has no DOM library
and no ambient types, so a browser global does not compile.
`src/purity.test.ts` rejects imports from outside the package, runtime
dependencies, and globals reached through a cast. The tests run in Node, never
in jsdom.

A test that needs a real browser API lives in `web/`, next to the adapter it
exercises. Run the `web/` checks too after a change here: the PWA type-checks
this source under its own options, and `web/src/test/moduleGraph.test.ts` fails
on a module nothing imports.

Go reads two files here as text, to keep the server's rules equal to the
client's: `src/mail/html/policy.ts` (`internal/mailhtml`) and
`src/mail/blockedExtensions.ts` (`internal/jmap/mail`). A change to either list
needs the same change in Go.

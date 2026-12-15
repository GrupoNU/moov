/**
 * Erasing the account's data from this device when its session ends
 * (security audit 2026-12-15, AUTH-6 / CONT-4).
 *
 * # Why this exists
 *
 * `auth/session.ts` keeps the credential in sessionStorage precisely so a user
 * on a shared machine leaves nothing behind. The offline layer then undid that:
 * the `moov-offline` database held mailbox lists, 200 headers per folder, the
 * last 100 message bodies, the address index and the outbox — in clear, on
 * disk, with no TTL — and sign-out erased only the credential. The next person
 * at a kiosk could read it all from DevTools.
 *
 * So every way a session ENDS (an explicit sign-out, a 401, an expired or
 * revoked delegated session) calls {@link wipeAccountData}, which removes:
 *
 *   1. the whole IndexedDB database — cache, address index AND outbox (see the
 *      outbox note below);
 *   2. the localStorage keys that describe the account rather than the device
 *      ({@link ACCOUNT_LOCAL_KEYS});
 *   3. any service-worker cache entry that is not the public app shell, the
 *      offline page or a content-hashed asset ({@link purgeServiceWorkerCaches}).
 *
 * # What deliberately survives, and why it is safe
 *
 * localStorage keeps the DEVICE's preferences: theme, rail/pane geometry, the
 * compose body mode and the offline-cache depth. They say nothing about whose
 * mail this was, and keeping them means the next sign-in on a personal machine
 * does not flash the wrong theme. The keys that DO go are the ones carrying
 * account content (recent searches, label names) or that the one-time prefs
 * migration would push UP into whichever account signs in next (label metadata,
 * the autocomplete opt-out) — a cross-account write, not just a leftover.
 *
 * The service worker's shell and assets survive for the same reason: after
 * CONT-6 they are byte-for-byte what the server hands every anonymous visitor.
 *
 * # The outbox
 *
 * The database is deleted whole, outbox included. A deliberate sign-out with
 * unsent messages asks first (MailScreen), so nothing is lost silently there.
 * An INVOLUNTARY end — a revoked or expired session — wipes it too: the session
 * ending is exactly the moment this device stops being trusted with the
 * account (a revocation is often BECAUSE the device is not), and unsent mail
 * is mail. The alternative, keeping plaintext drafts on disk until the same
 * account happens to sign in again, is the leak this module exists to close.
 *
 * # Never throws
 *
 * Like the rest of `offline/`, every step resolves: a sign-out that rejected
 * would leave the user looking at a mailbox they asked to leave.
 */

import { ADDRESS_SCAN_DONE_KEY } from "./addressStore";
import { DB_NAME, defaultFactory, deleteDatabase, type IdbFactory } from "./idb";

/**
 * localStorage keys that hold account data and must not outlive the session.
 *
 * The writers keep their own names private; `wipe.test.ts` pins each of them
 * against this list, so renaming one fails a test instead of silently ending
 * its erasure.
 */
export const ACCOUNT_LOCAL_KEYS: readonly string[] = [
  // Free-text queries: "from:lawyer@…", a colleague's name. Account content.
  "moov.search.recent",
  // Label names and colours, plus labels created on this browser. Account
  // content, and the prefs migration would push them into the NEXT account.
  "moov.labels.v1",
  // The autocomplete opt-out mirror. Same migration hazard as the labels.
  "moov.addressAutocomplete.v1",
  // "The Sent scan already ran" — false the moment the index is deleted.
  ADDRESS_SCAN_DONE_KEY,
];

/** The subset of the Cache Storage API the purge uses. */
export interface CacheStorageLike {
  keys(): Promise<readonly string[]>;
  open(name: string): Promise<{
    keys(): Promise<readonly Request[]>;
    match(request: Request): Promise<Response | undefined>;
    delete(request: Request): Promise<boolean>;
  }>;
}

/** The targets, injectable for tests; production reads the browser's own. */
export interface WipeTargets {
  readonly indexedDB?: (IdbFactory & Partial<Pick<IDBFactory, "deleteDatabase">>) | undefined;
  readonly caches?: CacheStorageLike | undefined;
  readonly localStorage?: Pick<Storage, "removeItem"> | undefined;
}

/** The service worker's own cache-name prefix (`public/sw.js`). */
const SW_CACHE_PREFIX = "moov-";

/** The shell and offline page the worker precaches; see `public/sw.js`. */
const SHELL_PATHS = new Set(["/index.html", "/offline.html"]);

function browserTargets(): WipeTargets {
  let caches: CacheStorageLike | undefined;
  let local: Storage | undefined;
  try {
    caches = typeof globalThis.caches === "undefined" ? undefined : globalThis.caches;
  } catch {
    caches = undefined;
  }
  try {
    local = globalThis.localStorage;
  } catch {
    local = undefined;
  }
  return { indexedDB: defaultFactory(), caches, localStorage: local };
}

/**
 * True for a cache entry that is public by construction: a hashed asset, or
 * the shell/offline page as HTML. Anything else is something the worker should
 * never have stored (CONT-6: the pre-fix worker kept ANY 200 navigation — a
 * mailbox export ZIP included — under the shell's key).
 */
async function isPublicEntry(
  cache: Awaited<ReturnType<CacheStorageLike["open"]>>,
  request: Request,
): Promise<boolean> {
  const path = new URL(request.url).pathname;
  if (path.startsWith("/assets/")) return true;
  if (!SHELL_PATHS.has(path)) return false;
  const response = await cache.match(request);
  const type = response?.headers.get("Content-Type") ?? "";
  return type.toLowerCase().startsWith("text/html");
}

/** Deletes every non-public entry from the service worker's caches. */
export async function purgeServiceWorkerCaches(
  caches: CacheStorageLike | undefined,
): Promise<void> {
  if (caches === undefined) return;
  try {
    const names = await caches.keys();
    for (const name of names) {
      // Scoped to our prefix: a co-hosted app's caches are not ours to touch.
      if (!name.startsWith(SW_CACHE_PREFIX)) continue;
      const cache = await caches.open(name);
      for (const request of await cache.keys()) {
        if (!(await isPublicEntry(cache, request))) await cache.delete(request);
      }
    }
  } catch {
    // Cache Storage blocked or evicted mid-walk: nothing more we can do.
  }
}

function clearAccountKeys(storage: Pick<Storage, "removeItem"> | undefined): void {
  if (storage === undefined) return;
  for (const key of ACCOUNT_LOCAL_KEYS) {
    try {
      storage.removeItem(key);
    } catch {
      // A blocked storage held nothing we could have written either.
    }
  }
}

/**
 * Erases the account's data from this device. Never rejects.
 *
 * The database delete is issued while the offline provider may still hold a
 * connection open (it closes on unmount, a render later). That is fine: the
 * open connection receives `versionchange` and closes (`idb.ts`), and a
 * deletion request is not cancelled by being blocked — it completes as soon as
 * the last connection goes away.
 */
export async function wipeAccountData(targets: WipeTargets = browserTargets()): Promise<void> {
  clearAccountKeys(targets.localStorage);
  await Promise.all([
    deleteDatabase(targets.indexedDB, DB_NAME),
    purgeServiceWorkerCaches(targets.caches),
  ]);
}

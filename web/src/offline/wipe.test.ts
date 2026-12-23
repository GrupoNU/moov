import { afterEach, beforeEach, describe, expect, it } from "vitest";

import { saveAddressAutocomplete } from "../mail/addressPrefs";
import { saveLabelState } from "@muu/core/mail/labelStore";
import { saveRecentSearches } from "@muu/core/mail/searchSuggestions";
import { saveThemePreference } from "../theme/theme";
import { FakeIndexedDB, installKeyRange } from "../test/fakeIndexedDB";
import { ADDRESS_SCAN_DONE_KEY } from "./addressStore";
import { DEFAULT_CACHE_DEPTH, saveCacheDepth } from "./cache";
import { DB_NAME, openDatabase, request, STORE_BODIES, withTransaction } from "./idb";
import {
  ACCOUNT_LOCAL_KEYS,
  purgeServiceWorkerCaches,
  wipeAccountData,
  type CacheStorageLike,
} from "./wipe";

/**
 * AUTH-6 / CONT-4: ending a session must leave no copy of the account's mail
 * on the device.
 *
 * Before this module, sign-out erased the credential and nothing else: the
 * `muu-offline` database kept headers, the last hundred bodies, the address
 * index and the outbox in clear on disk, and `deleteDatabase` — documented as
 * "the sign-out path" — had no caller outside its own test.
 */

let restoreKeyRange: () => void;

beforeEach(() => {
  restoreKeyRange = installKeyRange();
});

afterEach(() => {
  restoreKeyRange();
});

/** A Storage that records every key, so a test can see what was written where. */
function recordingStorage(): Storage & { readonly data: Map<string, string> } {
  const data = new Map<string, string>();
  return {
    data,
    get length() {
      return data.size;
    },
    clear: () => {
      data.clear();
    },
    getItem: (key: string) => data.get(key) ?? null,
    key: (index: number) => [...data.keys()][index] ?? null,
    removeItem: (key: string) => {
      data.delete(key);
    },
    setItem: (key: string, value: string) => {
      data.set(key, value);
    },
  };
}

describe("wipeAccountData", () => {
  it("deletes the offline database", async () => {
    const factory = new FakeIndexedDB();
    const db = await openDatabase(factory as unknown as IDBFactory, DB_NAME);
    expect(db).toBeDefined();
    if (db === undefined) return;
    await withTransaction(db, [STORE_BODIES], "readwrite", async (tx) => {
      await request(
        tx.objectStore(STORE_BODIES).put({ id: "e1", accountId: "a1", lastReadAt: 1 }),
      );
    });
    db.close();

    await wipeAccountData({ indexedDB: factory as unknown as IDBFactory });

    const reopened = await openDatabase(factory as unknown as IDBFactory, DB_NAME);
    if (reopened === undefined) throw new Error("reopen failed");
    const rows = await withTransaction(reopened, [STORE_BODIES], "readonly", (tx) =>
      request(tx.objectStore(STORE_BODIES).getAll()),
    );
    expect(rows).toEqual([]);
  });

  it("removes the account's keys from localStorage and keeps the device's preferences", async () => {
    const storage = recordingStorage();
    saveRecentSearches(["from:boss@example.test"], storage);
    saveLabelState({ known: ["$label_divorce"], metadata: {} }, storage);
    saveAddressAutocomplete(false, storage);
    storage.setItem(ADDRESS_SCAN_DONE_KEY, "1");
    saveThemePreference("dark", storage);
    saveCacheDepth(DEFAULT_CACHE_DEPTH, storage);

    await wipeAccountData({ localStorage: storage });

    for (const key of ACCOUNT_LOCAL_KEYS) {
      expect(storage.getItem(key)).toBeNull();
    }
    // Device preferences survive: they say nothing about the account.
    expect(storage.data.size).toBe(2);
  });

  it("never rejects when every target is missing or broken", async () => {
    const throwing = {
      removeItem: () => {
        throw new Error("SecurityError");
      },
    };
    await expect(
      wipeAccountData({ indexedDB: undefined, caches: undefined, localStorage: throwing }),
    ).resolves.toBeUndefined();
  });
});

describe("ACCOUNT_LOCAL_KEYS", () => {
  /*
   * The list is the only thing that decides what sign-out erases from
   * localStorage, and the writers keep their key names private. These pins are
   * the agreement between the two: if a writer renames its key, the old name
   * would silently stop being wiped, and this fails instead.
   */
  it.each([
    ["recent searches", (s: Storage) => { saveRecentSearches(["q"], s); }],
    ["label state", (s: Storage) => { saveLabelState({ known: [], metadata: {} }, s); }],
    ["address autocomplete", (s: Storage) => { saveAddressAutocomplete(true, s); }],
  ])("covers the key %s is written under", (_name, write) => {
    const storage = recordingStorage();
    write(storage);
    const written = [...storage.data.keys()];
    expect(written).toHaveLength(1);
    expect(ACCOUNT_LOCAL_KEYS).toContain(written[0]);
  });

  it("covers the address scan marker", () => {
    expect(ACCOUNT_LOCAL_KEYS).toContain(ADDRESS_SCAN_DONE_KEY);
  });
});

/** An in-memory Cache Storage with just the calls the purge makes. */
function fakeCaches(
  contents: Record<string, Record<string, string>>,
): CacheStorageLike & { readonly snapshot: () => Record<string, string[]> } {
  const stores = new Map(
    Object.entries(contents).map(([name, entries]) => [name, new Map(Object.entries(entries))]),
  );
  const origin = "https://mail.example.test";
  return {
    keys: () => Promise.resolve([...stores.keys()]),
    open: (name: string) => {
      const entries = stores.get(name) ?? new Map<string, string>();
      return Promise.resolve({
        keys: () =>
          Promise.resolve([...entries.keys()].map((path) => new Request(`${origin}${path}`))),
        match: (req: Request) => {
          const type = entries.get(new URL(req.url).pathname);
          return Promise.resolve(
            type === undefined
              ? undefined
              : new Response("x", { headers: { "Content-Type": type } }),
          );
        },
        delete: (req: Request) => {
          return Promise.resolve(entries.delete(new URL(req.url).pathname));
        },
      });
    },
    snapshot: () =>
      Object.fromEntries([...stores].map(([name, entries]) => [name, [...entries.keys()]])),
  };
}

describe("purgeServiceWorkerCaches", () => {
  it("drops everything that is not the public shell, the offline page or a hashed asset", async () => {
    const caches = fakeCaches({
      "muu-v2": {
        // CONT-6: the pre-fix worker stored ANY 200 navigation as the shell.
        "/index.html": "application/zip",
        "/offline.html": "text/html; charset=utf-8",
        "/assets/index-abc.js": "text/javascript",
        "/admin/exports/x": "application/zip",
      },
      "muu-v3": {
        "/index.html": "text/html; charset=utf-8",
      },
      // A co-hosted app's cache is none of our business.
      "other-app": { "/private": "application/json" },
    });

    await purgeServiceWorkerCaches(caches);

    expect(caches.snapshot()).toEqual({
      "muu-v2": ["/offline.html", "/assets/index-abc.js"],
      "muu-v3": ["/index.html"],
      "other-app": ["/private"],
    });
  });

  it("is a no-op without Cache Storage", async () => {
    await expect(purgeServiceWorkerCaches(undefined)).resolves.toBeUndefined();
  });
});

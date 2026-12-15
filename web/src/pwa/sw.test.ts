// @vitest-environment node
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { runInNewContext } from "node:vm";

import { describe, expect, it } from "vitest";

/**
 * The service worker's caching rules (CONT-6, security audit 2026-12-15).
 *
 * `public/sw.js` is served verbatim, so it is loaded here as the browser loads
 * it — evaluated as a script against a fake `self`/`caches`/`fetch` — rather
 * than imported. The defect this pins: the worker stored ANY successful
 * navigation as the app shell, so a mailbox export opened in a tab (`GET
 * /admin/exports/{id}?sig=…`, a ZIP of the whole mailbox) was persisted in
 * Cache Storage under `/index.html`, outside sign-out and past the link's TTL,
 * and then served as the "shell" on the next offline boot.
 */

const here = dirname(fileURLToPath(import.meta.url));
const source = readFileSync(resolve(here, "../../public/sw.js"), "utf8");
const ORIGIN = "https://mail.example.test";

type Listener = (event: unknown) => void;

function loadWorker(network: (url: string) => Response) {
  const listeners = new Map<string, Listener>();
  const stores = new Map<string, Map<string, Response>>();
  const cacheFor = (name: string) => {
    let entries = stores.get(name);
    if (entries === undefined) {
      entries = new Map();
      stores.set(name, entries);
    }
    const map = entries;
    const key = (req: Request | string) =>
      new URL(typeof req === "string" ? req : req.url, ORIGIN).pathname;
    return {
      put: (req: Request | string, res: Response) => {
        map.set(key(req), res);
        return Promise.resolve();
      },
      match: (req: Request | string) => Promise.resolve(map.get(key(req))?.clone()),
      add: (req: Request | string) => {
        map.set(key(req), network(new URL(key(req), ORIGIN).toString()));
        return Promise.resolve();
      },
    };
  };
  const context = {
    self: {
      location: { origin: ORIGIN },
      addEventListener: (type: string, fn: Listener) => listeners.set(type, fn),
      skipWaiting: () => Promise.resolve(),
      clients: { claim: () => Promise.resolve() },
    },
    caches: {
      open: (name: string) => Promise.resolve(cacheFor(name)),
      keys: () => Promise.resolve([...stores.keys()]),
      delete: (name: string) => Promise.resolve(stores.delete(name)),
    },
    fetch: (input: Request | string) =>
      Promise.resolve(
        network(typeof input === "string" ? new URL(input, ORIGIN).toString() : input.url),
      ),
    URL,
    Request,
    Response,
    console,
  };
  runInNewContext(source, context);

  /** Dispatches a navigation; resolves the response, or undefined if not intercepted. */
  async function navigate(path: string): Promise<Response | undefined> {
    let responded: Promise<Response> | undefined;
    const request = new Request(`${ORIGIN}${path}`);
    // `mode` cannot be set to "navigate" on a constructed Request; the worker
    // only reads it, so a view with the property overridden is enough.
    const navigation = new Proxy(request, {
      get: (target, prop) =>
        prop === "mode" ? "navigate" : (Reflect.get(target, prop) as unknown),
    });
    listeners.get("fetch")?.({
      request: navigation,
      respondWith: (p: Promise<Response>) => {
        responded = p;
      },
    });
    return responded === undefined ? undefined : await responded;
  }

  function storedShell(): Response | undefined {
    for (const entries of stores.values()) {
      const hit = entries.get("/index.html");
      if (hit !== undefined) return hit;
    }
    return undefined;
  }

  return { navigate, storedShell, stores };
}

const html = () =>
  new Response("<!doctype html><title>shell</title>", {
    status: 200,
    headers: { "Content-Type": "text/html; charset=utf-8" },
  });

const zip = () =>
  new Response("PK\u0003\u0004 the whole mailbox", {
    status: 200,
    headers: { "Content-Type": "application/zip" },
  });

describe("sw.js navigation caching", () => {
  it("never intercepts moovd's accounts API or delegated sign-in endpoints", async () => {
    const worker = loadWorker(zip);
    expect(await worker.navigate("/admin/exports/x1?exp=1&sig=abc")).toBeUndefined();
    expect(await worker.navigate("/auth/delegated/renew")).toBeUndefined();
    expect(worker.storedShell()).toBeUndefined();
  });

  it("still handles the delegated LANDING route, which is a PWA screen", async () => {
    const worker = loadWorker(html);
    const response = await worker.navigate("/auth/delegated");
    expect(response?.headers.get("Content-Type")).toContain("text/html");
  });

  it("does not store a non-HTML navigation as the shell", async () => {
    // A route the bypass list does not know yet, answered by something that
    // is not the shell: the content type is the second line of defence.
    const worker = loadWorker(zip);
    const response = await worker.navigate("/some/future/download");
    expect(response?.headers.get("Content-Type")).toBe("application/zip");
    expect(worker.storedShell()).toBeUndefined();
  });

  it("stores the shell from an ordinary app route", async () => {
    const worker = loadWorker(html);
    await worker.navigate("/mail/inbox");
    // The put is fire-and-forget inside the worker; let it land.
    await new Promise((r) => setTimeout(r, 0));
    const shell = worker.storedShell();
    expect(shell?.headers.get("Content-Type")).toContain("text/html");
  });
});

// @vitest-environment node
import { createHash } from "node:crypto";
import { readdirSync, readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

import { describe, expect, it } from "vitest";

/**
 * The app shell's Content-Security-Policy (audit 2026-12-15, CONT-1 /
 * INFRA-4), pinned where it is actually defined: the Caddyfiles — the generic
 * `deploy/Caddyfile` baked into the moov-web release image, plus any private
 * deployment overlay in the checkout (`deploy/<name>/Caddyfile*`, git-ignored).
 * They must all carry the same policy, so every assertion below runs against each.
 *
 * Why a test over a config file. The CSP is the containment layer for any
 * script injection in the app's origin — the origin whose sessionStorage
 * holds the mailbox password (AUTH-7). It fails in two silent ways: someone
 * "fixes" a blocked inline script by adding `'unsafe-inline'`, which voids
 * it, or someone edits an inline script and the pinned hash no longer
 * matches, which breaks it in production only (jsdom does not enforce CSP).
 * Both fail here first.
 */

const here = dirname(fileURLToPath(import.meta.url));
const webRoot = resolve(here, "../..");
const read = (path: string): string => readFileSync(resolve(webRoot, path), "utf8");

/** The Caddyfiles that serve the shell: generic (release image) and any overlays. */
const deployDir = resolve(webRoot, "../deploy");
const CADDYFILES = [
  "../deploy/Caddyfile",
  ...readdirSync(deployDir, { withFileTypes: true })
    .filter((entry) => entry.isDirectory())
    .flatMap((dir) =>
      readdirSync(resolve(deployDir, dir.name))
        .filter((file) => file.startsWith("Caddyfile"))
        .map((file) => `../deploy/${dir.name}/${file}`),
    ),
];
/** Every HTML document Caddy serves as part of the shell, with inline script. */
const SHELL_DOCUMENTS = ["index.html", "public/offline.html"] as const;

/** The policy the PWA's `handle` block sets on the shell's responses. */
function shellPolicy(caddyfile: string, path: string): string {
  const matches = [...caddyfile.matchAll(/^\s*header Content-Security-Policy "([^"]+)"/gm)];
  expect(matches, `exactly one shell CSP in ${path}`).toHaveLength(1);
  return matches[0]?.[1] ?? "";
}

function directives(policy: string): Map<string, string[]> {
  const map = new Map<string, string[]>();
  for (const part of policy.split(";")) {
    const [name, ...values] = part.trim().split(/\s+/);
    if (name === undefined || name === "") continue;
    expect(map.has(name), `directive ${name} declared twice`).toBe(false);
    map.set(name.toLowerCase(), values);
  }
  return map;
}

/** The bodies of the classic inline scripts of an HTML document. */
function inlineScripts(html: string): string[] {
  const withoutComments = html.replace(/<!--[\s\S]*?-->/g, "");
  return [...withoutComments.matchAll(/<script(\s[^>]*)?>([\s\S]*?)<\/script>/gi)]
    .filter((match) => !/\ssrc\s*=/i.test(match[1] ?? ""))
    .map((match) => match[2] ?? "");
}

const sha256 = (text: string): string =>
  `'sha256-${createHash("sha256").update(text, "utf8").digest("base64")}'`;

it("every Caddyfile carries the same shell CSP", () => {
  const [generic, ...overlays] = CADDYFILES.map((path) => shellPolicy(read(path), path));
  for (const overlay of overlays) expect(overlay).toBe(generic);
});

describe.each(CADDYFILES)("the shell CSP in %s", (path) => {
  const policy = directives(shellPolicy(read(path), path));

  it("is a fetch-restricting policy, not just frame-ancestors", () => {
    expect(policy.get("default-src")).toEqual(["'self'"]);
    expect(policy.get("object-src")).toEqual(["'none'"]);
    expect(policy.get("base-uri")).toEqual(["'none'"]);
    expect(policy.get("frame-ancestors")).toEqual(["'none'"]);
    expect(policy.get("form-action")).toEqual(["'self'"]);
    expect(policy.get("connect-src")).toEqual(["'self'"]);
    expect(policy.get("worker-src")).toEqual(["'self'"]);
    expect(policy.get("manifest-src")).toEqual(["'self'"]);
  });

  it("never allows inline or eval'd script", () => {
    const scriptSrc = policy.get("script-src");
    expect(scriptSrc).toBeDefined();
    for (const forbidden of [
      "'unsafe-inline'",
      "'unsafe-eval'",
      "'unsafe-hashes'",
      "*",
      "data:",
      "blob:",
      "https:",
      "http:",
    ]) {
      expect(scriptSrc, `script-src must not contain ${forbidden}`).not.toContain(forbidden);
    }
    expect(scriptSrc?.[0]).toBe("'self'");
  });

  it("allows exactly the inline scripts the shell documents carry, by hash", () => {
    const expected = new Set(
      SHELL_DOCUMENTS.flatMap((path) => inlineScripts(read(path))).map(sha256),
    );
    const pinned = new Set(
      (policy.get("script-src") ?? []).filter((value) => value.startsWith("'sha256-")),
    );
    // Equal sets: a missing hash breaks a page, a stale one is a standing
    // permission for a script that no longer exists.
    expect([...pinned].sort()).toEqual([...expected].sort());
  });

  it.each(SHELL_DOCUMENTS)("%s keeps its inline scripts on one line", (path) => {
    // A hash covers exact bytes. A multi-line script hashes differently on a
    // CRLF checkout (Windows, core.autocrlf) than on an LF one, so a bundle
    // built from the "wrong" checkout would ship a script its own CSP refuses.
    for (const script of inlineScripts(read(path))) {
      expect(script).not.toMatch(/[\r\n]/);
    }
  });

  it.each(SHELL_DOCUMENTS)("%s has no inline event-handler attributes", (path) => {
    // A hash does not cover `onclick="…"`; only 'unsafe-hashes' would, and
    // that is refused above.
    const html = read(path).replace(/<!--[\s\S]*?-->/g, "");
    expect(html).not.toMatch(/<[^>]+\son[a-z]+\s*=/i);
  });

  /*
   * The reading pane's <iframe srcdoc> INHERITS this policy (a srcdoc
   * document takes its creator's policy container) on top of its own meta
   * CSP (`mail/html/srcdoc.ts`). Both are enforced, so anything the message
   * needs must pass here too. These are the couplings; tightening either one
   * here silently breaks every newsletter.
   */
  describe("what the inherited reading-pane frame needs", () => {
    it("inline styles: <style> blocks and style attributes of mail HTML", () => {
      expect(policy.get("style-src")).toContain("'unsafe-inline'");
    });

    it("images: data: (cid parts) and the same-origin image proxy", () => {
      const img = policy.get("img-src") ?? [];
      expect(img).toContain("data:");
      expect(img).toContain("'self'");
    });

    it("the frame itself", () => {
      expect(policy.get("frame-src")).toBeDefined();
    });
  });
});

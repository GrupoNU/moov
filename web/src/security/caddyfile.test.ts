// @vitest-environment node
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

import { describe, expect, it } from "vitest";

/**
 * The edge must not overwrite moovd's own Content-Security-Policy
 * (audit 2026-12-15, CONT-2).
 *
 * moovd answers attachment downloads, the image proxy and branding assets with
 * `Content-Security-Policy: default-src 'none'; sandbox` — the layer that keeps
 * an attacker-supplied file served `inline` (a PDF) from running in the app's
 * origin. Caddy's site-wide `header` block contains a deletion (`-Server`),
 * which makes the whole block DEFERRED: it runs when the response is written,
 * after the upstream's headers are copied, so a plain `Content-Security-Policy
 * "frame-ancestors 'none'"` there REPLACED moovd's policy on every proxied
 * response. The `?` prefix sets it only when the response has none.
 */

const here = dirname(fileURLToPath(import.meta.url));
const caddyfile = readFileSync(resolve(here, "../../../deploy/pilot/Caddyfile.public"), "utf8");

/** The site-wide `header { … }` block of the application vhost. */
function siteHeaderBlock(): string {
  const match = /\n\theader \{\n([\s\S]*?)\n\t\}/.exec(caddyfile.replace(/\r\n/g, "\n"));
  expect(match, "the site-wide header block").not.toBeNull();
  return match?.[1] ?? "";
}

describe("Caddyfile.public site-wide headers", () => {
  it("sets the CSP only when the response has none, so moovd's survives", () => {
    const lines = siteHeaderBlock()
      .split("\n")
      .map((line) => line.trim())
      .filter((line) => !line.startsWith("#") && line !== "");
    const csp = lines.filter((line) => /^[?+>-]?Content-Security-Policy\b/i.test(line));
    expect(csp).toEqual([`?Content-Security-Policy "frame-ancestors 'none'"`]);
  });
});

// @vitest-environment node
import { readdirSync, readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

import { describe, expect, it } from "vitest";

/**
 * The edge Caddyfiles: the GENERIC one baked into the moov-web release image
 * (`deploy/Caddyfile`), plus any private deployment overlay present in the
 * checkout (`deploy/<name>/Caddyfile*`; such directories are git-ignored, so
 * an operator who keeps their own edge config there gets it pinned too).
 *
 * An overlay must stay equivalent to the generic file on everything that is
 * security or routing: the site-wide headers, the routes handed to moovd, the
 * cache policy and the access-log redaction. The shell CSP is pinned in csp.test.ts; the log
 * redaction against moovd's capabilities in internal/jmaphttp/caddy_log_test.go.
 *
 * # The edge must not overwrite moovd's own Content-Security-Policy
 * (audit 2026-12-15, CONT-2)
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
const deployDir = resolve(here, "../../../deploy");
const read = (path: string): string =>
  readFileSync(resolve(deployDir, path), "utf8").replace(/\r\n/g, "\n");

const GENERIC = "Caddyfile";
/** Private deployment overlays in this checkout (none in a clean clone). */
const OVERLAYS = readdirSync(deployDir, { withFileTypes: true })
  .filter((entry) => entry.isDirectory())
  .flatMap((dir) =>
    readdirSync(resolve(deployDir, dir.name))
      .filter((file) => file.startsWith("Caddyfile"))
      .map((file) => `${dir.name}/${file}`),
  );
const CADDYFILES = [GENERIC, ...OVERLAYS];

/** Directive lines of a block body: comments and blank lines dropped. */
function directiveLines(body: string): string[] {
  return body
    .split("\n")
    .map((line) => line.trim())
    .filter((line) => !line.startsWith("#") && line !== "");
}

/** The site-wide `header { … }` block of the application vhost. */
function siteHeaderBlock(caddyfile: string): string {
  const match = /\n\theader \{\n([\s\S]*?)\n\t\}/.exec(caddyfile);
  expect(match, "the site-wide header block").not.toBeNull();
  return match?.[1] ?? "";
}

/** The path matcher of the routes handed to moovd. */
function jmapPaths(caddyfile: string): string[] {
  const match = /^\s*@jmap path (.+)$/m.exec(caddyfile);
  expect(match, "the @jmap matcher").not.toBeNull();
  return (match?.[1] ?? "").trim().split(/\s+/);
}

/** The body of the `handle @jmap { … }` block. */
function jmapHandle(caddyfile: string): string {
  const match = /\n\thandle @jmap \{\n([\s\S]*?)\n\t\}/.exec(caddyfile);
  expect(match, "the handle @jmap block").not.toBeNull();
  return match?.[1] ?? "";
}

describe.each(CADDYFILES)("%s site-wide headers", (path) => {
  const caddyfile = read(path);

  it("sets the CSP only when the response has none, so moovd's survives", () => {
    const csp = directiveLines(siteHeaderBlock(caddyfile)).filter((line) =>
      /^[?+>-]?Content-Security-Policy\b/i.test(line),
    );
    expect(csp).toEqual([`?Content-Security-Policy "frame-ancestors 'none'"`]);
  });

  it("asserts every generic security header", () => {
    const lines = directiveLines(siteHeaderBlock(caddyfile));
    expect(lines).toContain(`Strict-Transport-Security "max-age=63072000; includeSubDomains"`);
    expect(lines).toContain(`X-Frame-Options "DENY"`);
    expect(lines).toContain(`X-Content-Type-Options "nosniff"`);
    expect(lines).toContain(`Referrer-Policy "strict-origin-when-cross-origin"`);
    expect(lines).toContain(
      `Permissions-Policy "camera=(), microphone=(), geolocation=(), interest-cohort=()"`,
    );
    expect(lines).toContain("-Server");
  });

  it("revalidates the shell and caches only content-hashed assets for a year", () => {
    expect(caddyfile).toMatch(/^\s*@immutable path \/assets\/\*$/m);
    expect(caddyfile).toMatch(
      /^\s*header @immutable Cache-Control "public, max-age=31536000, immutable"$/m,
    );
    expect(caddyfile).toMatch(/^\s*@shell not path \/assets\/\*$/m);
    expect(caddyfile).toMatch(/^\s*header @shell Cache-Control "no-cache"$/m);
  });

  it("streams SSE through the proxy unbuffered and without a read timeout", () => {
    const handle = jmapHandle(caddyfile);
    expect(handle).toMatch(/^\s*flush_interval -1$/m);
    expect(handle).toMatch(/^\s*read_timeout 0$/m);
  });

  it("keeps the admin API off and trusts no client X-Forwarded-*", () => {
    expect(caddyfile).toMatch(/^\s*admin off$/m);
    expect(caddyfile).toMatch(/^\s*trusted_proxies static$/m);
  });
});

if (OVERLAYS.length === 0) {
  it.skip("an overlay matches the generic Caddyfile (no deploy/<name>/Caddyfile* in this checkout)", () => {});
}

describe.each(OVERLAYS)("the overlay %s", (path) => {
  const generic = read(GENERIC);
  const overlay = read(path);

  it("carries exactly the generic site-wide headers", () => {
    expect(directiveLines(siteHeaderBlock(overlay))).toEqual(
      directiveLines(siteHeaderBlock(generic)),
    );
  });

  it("hands moovd exactly the generic routes", () => {
    expect(jmapPaths(overlay)).toEqual(jmapPaths(generic));
  });
});

describe("the generic Caddyfile (moov-web release image)", () => {
  const generic = read(GENERIC);

  it("hands moovd the delegated-session routes, not the PWA route", () => {
    // The trailing slash of /auth/delegated/ is load-bearing: /auth/delegated
    // itself is a PWA route (see the comment in the Caddyfile).
    expect(jmapPaths(generic)).toContain("/auth/delegated/*");
    expect(jmapPaths(generic)).not.toContain("/auth/delegated*");
  });

  it("is configured only through the documented environment variables", () => {
    expect(generic).toMatch(/^\s*email \{\$MOOV_ACME_EMAIL\}$/m);
    expect(generic).toMatch(/^\{\$MOOV_DOMAINS\} \{$/m);
    expect(generic).toMatch(/^\s*reverse_proxy \{\$MOOV_UPSTREAM:moovd:8620\} \{$/m);
    const variables = new Set([...generic.matchAll(/\{\$([A-Z0-9_]+)/g)].map((m) => m[1]));
    expect([...variables].sort()).toEqual(["MOOV_ACME_EMAIL", "MOOV_DOMAINS", "MOOV_UPSTREAM"]);
  });

  it("names no deployment: no hostname, address or mailbox of anyone's install", () => {
    const code = generic
      .split("\n")
      .filter((line) => !line.trim().startsWith("#"))
      .join("\n");
    // Comments are checked too: any domain name, anywhere in the file, must be
    // a reserved example domain (RFC 2606), never a real deployment's.
    // File names (index.html, csp.test.ts…) share the shape, so a token whose
    // last label is a file extension is not a host.
    const fileExtension = /\.(html|js|ts|sh|json|md|ya?ml|css|png|svg|ico|webmanifest|public|log)$/i;
    const domains = generic.match(/\b[a-z0-9-]+(?:\.[a-z0-9-]+)*\.[a-z]{2,}\b/gi) ?? [];
    const real = domains.filter(
      (d) =>
        !fileExtension.test(d) &&
        !/(^|\.)example\.(com|net|org)$/i.test(d) &&
        !/\.(test|example|invalid|localhost)$/i.test(d),
    );
    expect(real, "a real domain name").toEqual([]);
    // Loopback (the health listener) is not anyone's deployment.
    expect(generic.replaceAll("127.0.0.1", ""), "an IPv4 literal").not.toMatch(
      /\b\d{1,3}(\.\d{1,3}){3}\b/,
    );
    expect(generic, "an email address").not.toMatch(/[\w.+-]+@[\w-]+\.[\w.-]+/);
    // The only host the configuration itself may name is the default upstream.
    expect(code, "a fully qualified hostname").not.toMatch(/\b[a-z0-9-]+\.(com|net|org|cloud|ar|events|io)\b/i);
  });

  it("logs to stdout, so the image runs with a read-only root filesystem", () => {
    expect(generic).toMatch(/^\s*output stdout$/m);
    expect(generic).not.toMatch(/^\s*output file\b/m);
  });

  it("answers the image HEALTHCHECK on loopback only", () => {
    const match = /\nhttp:\/\/127\.0\.0\.1:8081 \{\n([\s\S]*?)\n\}/.exec(generic);
    expect(match, "the health site block").not.toBeNull();
    const lines = directiveLines(match?.[1] ?? "");
    expect(lines).toEqual(["bind 127.0.0.1", `respond /healthz "ok" 200`, "respond 404"]);
  });

  it("serves the PWA from the path the image installs it at", () => {
    expect(generic).toMatch(/^\s*root \* \/srv\/moov-pwa$/m);
    expect(generic).toMatch(/^\s*try_files \{path\} \/index\.html$/m);
  });
});

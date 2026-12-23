/**
 * Build-time settings of the legal footer's source offer (AGPL-3.0 §13),
 * resolved by vite.config.ts in Node and inlined with `define`.
 *
 * Kept in `src/` (and free of Node and DOM APIs) so the same pure functions
 * are typechecked by both tsconfig projects and unit-tested with the app.
 */

/** Upstream Muu. The default offer, and what a plain build ships. */
export const DEFAULT_SOURCE_URL = "https://github.com/GrupoNU/muu";

/**
 * The repository a build offers as "the source" (MUU_SOURCE_URL).
 *
 * §13 obliges whoever runs a MODIFIED Muu to offer users the source of that
 * modification, so a fork must be able to point the footer at its own
 * repository without patching code. The value is validated here, at build
 * time, because a malformed one would ship a dead or misleading offer to
 * every user — failing the build is the honest outcome.
 *
 * Accepted: an https URL of a repository (host plus at least one path
 * segment), without credentials, query or fragment. A trailing slash is
 * dropped so `${url}/tree/${commit}` stays well formed.
 */
export function resolveSourceUrl(raw: string | undefined): string {
  const value = (raw ?? "").trim();
  if (value === "") return DEFAULT_SOURCE_URL;

  const refuse = (why: string): never => {
    throw new Error(`MUU_SOURCE_URL ${JSON.stringify(value)} is not usable: ${why}`);
  };

  if (/\s/.test(value)) refuse("it contains whitespace");
  let url: URL;
  try {
    url = new URL(value);
  } catch {
    return refuse("it is not an absolute URL");
  }
  if (url.protocol !== "https:") refuse("it must be an https:// URL");
  if (url.username !== "" || url.password !== "") refuse("it must not carry credentials");
  if (url.search !== "" || value.includes("?")) refuse("it must not carry a query string");
  if (url.hash !== "" || value.includes("#")) refuse("it must not carry a fragment");

  const path = url.pathname.replace(/\/+$/, "");
  if (path === "") refuse("it names a host, not a repository");

  return `${url.origin}${path}`;
}

/**
 * The commit a build was made from.
 *
 * MUU_COMMIT first: a container build has no .git in its context, so the
 * release pipeline passes the commit in. "unknown" is the Dockerfile's own
 * default for an unset build argument and means "not given". Otherwise git,
 * and "dev" when there is no git either — a downstream source tarball must
 * still build (the footer then offers the repository root).
 */
export function resolveCommit(envValue: string | undefined, fromGit: () => string): string {
  const fromEnv = (envValue ?? "").trim();
  if (fromEnv !== "" && fromEnv !== "unknown") return fromEnv;
  try {
    return fromGit().trim() || "dev";
  } catch {
    return "dev";
  }
}

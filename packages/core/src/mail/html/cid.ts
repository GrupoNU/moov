/**
 * The comparable form of a content-id, from either side of the match.
 *
 * `<img src="cid:part1@x">` and a part's `cid` property ("part1@x", or the
 * raw header's "<part1@x>") must meet in the middle: strip the scheme, the
 * angle brackets and surrounding whitespace, and undo percent-encoding — an
 * id with an `@` or a `/` is routinely encoded on one side only. Case is
 * preserved (RFC 2392 ids are case-sensitive) but the LOOKUP the parent builds
 * is case-insensitive as a fallback, because senders disagree with the RFC.
 */
export function normalizeCid(raw: string): string {
  let id = raw.trim();
  if (id.toLowerCase().startsWith("cid:")) id = id.slice(4);
  try {
    id = decodeURIComponent(id);
  } catch {
    // Not percent-encoded, or malformed: compare the bytes as given.
  }
  id = id.trim();
  if (id.startsWith("<") && id.endsWith(">")) id = id.slice(1, -1);
  return id.trim();
}

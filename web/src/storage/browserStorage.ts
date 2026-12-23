/**
 * This browser's localStorage, or `undefined` where there is none.
 *
 * Reading the property can itself throw (a sandboxed document, storage blocked
 * by policy), so callers take it from here and hand it to @muu/core, which
 * treats a missing store as an empty one.
 */
export function browserStorage(): Storage | undefined {
  try {
    return globalThis.localStorage;
  } catch {
    return undefined;
  }
}

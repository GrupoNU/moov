import { brandName, type FormatKey, type Locale, type PlainKey, type Strings } from "./strings";

/** The string table, bound to a locale and to the brand of the account. */
export interface Translation {
  /** Looks up a string, supplying the brand name to those that take it. */
  readonly t: (key: PlainKey) => string;
  /** Calls a formatting string with its parameters. */
  readonly format: <K extends FormatKey>(
    key: K,
    ...args: Strings[K] extends (...args: infer A) => string ? A : never
  ) => string;
  readonly locale: Locale;
  /** The brand `t` is bound to — for the rare caller that composes a name. */
  readonly brand: string;
}

/**
 * Binds a string table to a locale and a brand name.
 *
 * Each client keeps the result where its components can reach it (a React
 * context in both); what the lookup does is decided once, here.
 */
export function createTranslation(locale: Locale, strings: Strings, brand: string): Translation {
  return {
    locale,
    brand,
    t: (key) => {
      const value = strings[key];
      return typeof value === "function" ? value(brandName(brand)) : value;
    },
    // The double cast is confined to this one line, and it is the standard
    // consequence of indexing a mapped type with a generic key: TypeScript
    // cannot prove that `strings[K]` is the function whose parameters `K`
    // implies, even though the Strings mapping guarantees it. The call sites
    // are fully checked — `format("shell.signedInAs", 42)` is an error —
    // which is where the safety needed to be.
    format: (key, ...args) =>
      (strings[key] as unknown as (...a: unknown[]) => string)(...args),
  };
}

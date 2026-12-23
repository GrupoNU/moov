import { createContext, useContext, useMemo, type ReactNode } from "react";
import { useBranding } from "../branding/BrandingProvider";
import {
  DEFAULT_LOCALE,
  locales,
  resolveLocale,
  type Locale,
  type Strings,
} from "@muu/core/i18n/strings";
import { createTranslation, type Translation } from "@muu/core/i18n/translation";

/**
 * The translation context.
 *
 * `t` is typed so that `t("login.submit")` is checked against the key set and
 * `t("typo")` does not compile. Keys whose value takes real parameters are
 * called through `format` instead, which keeps `t`'s return type a plain
 * string — a `t` that could return a function would push that union into every
 * call site.
 */
interface I18nContextValue {
  readonly locale: Locale;
  readonly strings: Strings;
}

const I18nContext = createContext<I18nContextValue | undefined>(undefined);

export interface I18nProviderProps {
  readonly children: ReactNode;
  /** Overrides detection; used by tests and by a future user preference. */
  readonly locale?: Locale;
  /** Injected for tests; defaults to the browser's list. */
  readonly languages?: readonly string[];
}

export function I18nProvider({
  children,
  locale,
  languages,
}: I18nProviderProps): React.JSX.Element {
  const value = useMemo<I18nContextValue>(() => {
    const resolved =
      locale ??
      resolveLocale(
        languages ?? (typeof navigator !== "undefined" ? navigator.languages : []) ?? [],
      );
    return { locale: resolved, strings: locales[resolved] ?? locales[DEFAULT_LOCALE] };
  }, [locale, languages]);

  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
}

function useI18nContext(): I18nContextValue {
  const context = useContext(I18nContext);
  if (context === undefined) {
    // A hard failure rather than a silent English fallback: rendering outside
    // the provider is a wiring bug, and a fallback would hide it until a user
    // saw untranslated text.
    throw new Error("useTranslation must be used inside an <I18nProvider>");
  }
  return context;
}

/** Access to the string table, bound to the host's brand. */
export function useTranslation(): Translation {
  const { locale, strings } = useI18nContext();
  // `useBranding` reads a context with a real default, so this works at any
  // depth — including ABOVE <BrandingProvider>, where the login screen's outer
  // I18nProvider lives. It resolves to Muu's own name there, which is correct:
  // an unbranded install is Muu.
  const { name } = useBranding();

  return useMemo(() => createTranslation(locale, strings, name), [locale, strings, name]);
}

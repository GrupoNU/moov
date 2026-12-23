import type { Branding } from "@muu/core/branding/branding";
import { derivePalette, type BrandPalette } from "@muu/core/branding/palette";

/**
 * The brand, applied to the page: CSS custom properties, the document title and
 * the theme-color meta. What the brand IS — the wire contract and its
 * validation — lives in @muu/core.
 */

/**
 * The custom properties the brand controls, with their values.
 *
 * The four customer seeds plus the per-theme accent family. tokens.css picks
 * `-light` in its light block and `-dark` in both dark blocks; JavaScript
 * NEVER writes `--color-accent` itself, because an inline value on :root wins
 * over every theme block and would freeze the accent in one theme.
 *
 * Exposed as data so the test that pins tokens.css's defaults iterates the
 * same names this function writes.
 */
export function brandSeeds(
  brand: Branding,
  palette: BrandPalette,
): Readonly<Record<string, string>> {
  return {
    "--brand-primary": brand.colors.primary,
    "--brand-on-primary": brand.colors.onPrimary,
    "--brand-splash-from": brand.colors.splashFrom,
    "--brand-splash-to": brand.colors.splashTo,

    "--brand-accent-light": palette.light.accent,
    "--brand-accent-hover-light": palette.light.accentHover,
    "--brand-accent-active-light": palette.light.accentActive,
    "--brand-on-accent-light": palette.light.onAccent,
    "--brand-accent-tint-light": palette.light.accentTint,
    "--brand-accent-tint-strong-light": palette.light.accentTintStrong,
    "--brand-accent-container-light": palette.light.accentContainer,
    "--brand-on-accent-container-light": palette.light.onAccentContainer,
    "--brand-selected-row-light": palette.light.selectedRow,
    "--brand-active-pill-light": palette.light.activePill,

    "--brand-accent-dark": palette.dark.accent,
    "--brand-accent-hover-dark": palette.dark.accentHover,
    "--brand-accent-active-dark": palette.dark.accentActive,
    "--brand-on-accent-dark": palette.dark.onAccent,
    "--brand-accent-tint-dark": palette.dark.accentTint,
    "--brand-accent-tint-strong-dark": palette.dark.accentTintStrong,
    "--brand-accent-container-dark": palette.dark.accentContainer,
    "--brand-on-accent-container-dark": palette.dark.onAccentContainer,
    "--brand-selected-row-dark": palette.dark.selectedRow,
    "--brand-active-pill-dark": palette.dark.activePill,
  };
}

/**
 * Writes the brand seeds onto the document root.
 *
 * ONLY seed properties are written — the customer's four plus the accent
 * family {@link derivePalette} guarantees at WCAG AA. Everything else in the
 * app is derived from them in CSS (tokens.css layer 2), which keeps
 * JavaScript out of the semantic-token business and keeps theme switching in
 * the stylesheet where it belongs.
 *
 * The palette is a parameter so the provider can compute it once per brand;
 * it defaults to deriving from the brand for callers with no reason to cache.
 */
export function applyBranding(
  brand: Branding,
  root: HTMLElement,
  palette: BrandPalette = derivePalette(brand.colors.primary, brand.colors.onPrimary),
): void {
  const style = root.style;
  for (const [name, value] of Object.entries(brandSeeds(brand, palette))) {
    style.setProperty(name, value);
  }
}

/**
 * Applies the brand's effects outside the token system: the document title and
 * the theme-color meta.
 *
 * Separate from applyBranding because these are document-level side effects
 * rather than styling, and a test for the token contract should not have to
 * assert about <title>.
 */
export function applyBrandingToDocument(brand: Branding, doc: Document): void {
  doc.title = brand.name;

  let meta = doc.querySelector<HTMLMetaElement>('meta[name="theme-color"]');
  if (!meta) {
    meta = doc.createElement("meta");
    meta.name = "theme-color";
    doc.head.appendChild(meta);
  }
  meta.content = brand.colors.primary;
}

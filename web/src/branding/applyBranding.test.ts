import { readFileSync } from "node:fs";
import { join } from "node:path";

import { describe, expect, it } from "vitest";

import { applyBranding, applyBrandingToDocument, brandSeeds } from "./applyBranding";
import { mergeBranding, MUU_DEFAULT_BRANDING } from "@muu/core/branding/branding";
import { derivePalette, THEME_SURFACES } from "@muu/core/branding/palette";

/**
 * The brand on the page, and the pins between tokens.css and the values
 * @muu/core computes. The stylesheet holds copies of both the default brand and
 * the palette's surfaces; these tests are what keeps the copies true.
 */

/** A complete, valid server document. */
const validDocument = {
  name: "Acme Mail",
  logoUrl: "/branding/assets/mail.acme.test/logo.png",
  splashUrl: "/branding/assets/mail.acme.test/splash.jpg",
  colors: {
    primary: "#C0FFEE",
    onPrimary: "#000000",
    splashFrom: "#102030",
    splashTo: "#405060",
  },
  tagline: "Correo de Acme",
  supportUrl: "mailto:it@acme.test",
  default: false,
};

describe("applyBranding", () => {
  it("writes every seed — the customer's four and the per-theme accent family — and nothing else", () => {
    const root = document.createElement("div");
    const brand = mergeBranding(validDocument);
    const palette = derivePalette(brand.colors.primary, brand.colors.onPrimary);
    applyBranding(brand, root, palette);

    expect(root.style.getPropertyValue("--brand-primary")).toBe("#c0ffee");
    expect(root.style.getPropertyValue("--brand-on-primary")).toBe("#000000");
    expect(root.style.getPropertyValue("--brand-splash-from")).toBe("#102030");
    expect(root.style.getPropertyValue("--brand-splash-to")).toBe("#405060");

    // The accent family is what derivePalette says, per theme. #c0ffee is
    // unreadable on white, so the light accent is NOT the primary — that is
    // the whole reason the family exists.
    const seeds = brandSeeds(brand, palette);
    expect(Object.keys(seeds)).toHaveLength(24);
    for (const [name, value] of Object.entries(seeds)) {
      expect(root.style.getPropertyValue(name), name).toBe(value);
    }
    expect(root.style.getPropertyValue("--brand-accent-light")).toBe(palette.light.accent);
    expect(palette.light.accent).not.toBe("#c0ffee");
    expect(root.style.getPropertyValue("--brand-accent-dark")).toBe("#c0ffee");
    expect(root.style.getPropertyValue("--brand-accent-tint-light")).toMatch(/^rgba\(/);
    /*
     * The tonal trio is derived from the ORIGINAL primary, not from the
     * adjusted accent — which is the whole reason it exists. #c0ffee is a
     * pale mint whose light accent is a deep green; if the container came
     * from that, the brand's hue would be gone from the chrome. Assert it is
     * still a LIGHT colour, i.e. that it came from the mint.
     */
    for (const name of [
      "--brand-accent-container-light",
      "--brand-selected-row-light",
      "--brand-active-pill-light",
    ]) {
      const value = root.style.getPropertyValue(name);
      expect(value, name).toMatch(/^#[0-9a-f]{6}$/);
      expect(Number.parseInt(value.slice(1, 3), 16), name).toBeGreaterThan(0x90);
    }

    // The contract of W-A2, sharpened: JavaScript writes SEEDS, CSS derives
    // the rest. A semantic token written from here would win over BOTH theme
    // blocks (an inline value on :root beats every stylesheet rule) and
    // freeze the accent in one theme.
    expect(root.style.length).toBe(24);
    expect(root.style.getPropertyValue("--color-accent")).toBe("");
    expect(root.style.getPropertyValue("--color-on-accent")).toBe("");
    expect(root.style.getPropertyValue("--surface-canvas")).toBe("");
    for (let i = 0; i < root.style.length; i++) {
      expect(root.style.item(i)).toMatch(/^--brand-/);
    }
  });

  it("derives the palette itself when the caller does not pass one", () => {
    const root = document.createElement("div");
    applyBranding(MUU_DEFAULT_BRANDING, root);
    expect(root.style.getPropertyValue("--brand-accent-light")).toBe("#111418");
    expect(root.style.getPropertyValue("--brand-on-accent-light")).toBe("#ffffff");
    expect(root.style.length).toBe(24);
  });
});

describe("applyBrandingToDocument", () => {
  it("sets the title and the theme-color meta", () => {
    const doc = document.implementation.createHTMLDocument("initial");
    applyBrandingToDocument(mergeBranding(validDocument), doc);

    expect(doc.title).toBe("Acme Mail");
    const meta = doc.querySelector('meta[name="theme-color"]');
    expect(meta?.getAttribute("content")).toBe("#c0ffee");
  });

  it("reuses an existing theme-color meta rather than adding a second", () => {
    const doc = document.implementation.createHTMLDocument("initial");
    const existing = doc.createElement("meta");
    existing.name = "theme-color";
    existing.content = "#000000";
    doc.head.appendChild(existing);

    applyBrandingToDocument(mergeBranding(validDocument), doc);
    expect(doc.querySelectorAll('meta[name="theme-color"]')).toHaveLength(1);
    expect(existing.content).toBe("#c0ffee");
  });
});

describe("the default brand in tokens.css", () => {
  /**
   * The Muu palette is duplicated in three places by design — Go's
   * DefaultBranding(), the seed block of tokens.css, and MUU_DEFAULT_BRANDING
   * — because each serves a consumer the others cannot reach. This test is the
   * pin that keeps the CSS copy and the TypeScript copy identical; a Go test
   * (TestBrandingDefaultColorsAreValid) pins its own.
   */
  it("matches the seed values in tokens.css", async () => {
    // Read from disk rather than through a `?raw` import: the test config
    // enables CSS-module processing, under which Vite resolves `?raw` on a
    // stylesheet to an empty string. `process.cwd()` is the web/ project root
    // when Vitest runs, which is a stable base that does not depend on
    // `import.meta.url` (an http URL under Vite, not a file one).
    const { readFile } = await import("node:fs/promises");
    const { join } = await import("node:path");
    const css = await readFile(join(process.cwd(), "src/styles/tokens.css"), "utf8");

    const seed = (name: string): string | undefined =>
      new RegExp(`--brand-${name}:\\s*(#[0-9a-fA-F]{3,6});`).exec(css)?.[1]?.toLowerCase();

    expect(seed("primary")).toBe(MUU_DEFAULT_BRANDING.colors.primary);
    expect(seed("on-primary")).toBe(MUU_DEFAULT_BRANDING.colors.onPrimary);
    expect(seed("splash-from")).toBe(MUU_DEFAULT_BRANDING.colors.splashFrom);
    expect(seed("splash-to")).toBe(MUU_DEFAULT_BRANDING.colors.splashTo);
  });

  /**
   * The accent family in tokens.css is derivePalette()'s OUTPUT for the Muu
   * primary, copied by hand so the first paint is right before any script
   * runs. This is the pin that makes the copy safe: every one of the twenty
   * per-theme seeds — the accent family and the tonal trio — must equal what
   * the function computes today.
   */
  it("has the per-theme accent seeds equal to derivePalette() of the defaults", async () => {
    const { readFile } = await import("node:fs/promises");
    const { join } = await import("node:path");
    const css = await readFile(join(process.cwd(), "src/styles/tokens.css"), "utf8");
    // Only the seed block (bare :root, before layer 3) may define --brand-*.
    const seedBlock = css.slice(0, css.indexOf("Layer 3"));

    const { primary, onPrimary } = MUU_DEFAULT_BRANDING.colors;
    const seeds = brandSeeds(MUU_DEFAULT_BRANDING, derivePalette(primary, onPrimary));
    for (const [name, value] of Object.entries(seeds)) {
      const declared = new RegExp(`${name}:\\s*([^;]+);`).exec(seedBlock)?.[1]?.trim();
      expect(declared, name).toBe(value);
    }
    // And no seed is declared twice — a second declaration further down would
    // silently win.
    for (const name of Object.keys(seeds)) {
      expect(css.match(new RegExp(`${name}:`, "g")), name).toHaveLength(1);
    }
  });

  it("routes every theme block's accent through its own seed, never through the primary", async () => {
    const { readFile } = await import("node:fs/promises");
    const { join } = await import("node:path");
    const css = await readFile(join(process.cwd(), "src/styles/tokens.css"), "utf8");
    const lightBlock = css.slice(
      css.indexOf("Layer 2"),
      css.indexOf("@media (prefers-color-scheme: dark)"),
    );
    const mediaDark = css.slice(
      css.indexOf("@media (prefers-color-scheme: dark)"),
      css.indexOf(':root[data-theme="dark"]'),
    );
    const attrDark = css.slice(css.indexOf(':root[data-theme="dark"]'));

    const tokens = [
      ["--color-accent", "--brand-accent"],
      ["--color-on-accent", "--brand-on-accent"],
      ["--color-accent-hover", "--brand-accent-hover"],
      ["--color-accent-active", "--brand-accent-active"],
      ["--color-accent-tint", "--brand-accent-tint"],
      ["--color-accent-tint-strong", "--brand-accent-tint-strong"],
      ["--color-accent-container", "--brand-accent-container"],
      ["--color-on-accent-container", "--brand-on-accent-container"],
      ["--color-selected-row", "--brand-selected-row"],
      ["--color-active-pill", "--brand-active-pill"],
    ] as const;
    for (const [semantic, seed] of tokens) {
      expect(lightBlock).toMatch(new RegExp(`${semantic}:\\s*var\\(${seed}-light\\);`));
      expect(mediaDark).toMatch(new RegExp(`${semantic}:\\s*var\\(${seed}-dark\\);`));
      expect(attrDark).toMatch(new RegExp(`${semantic}:\\s*var\\(${seed}-dark\\);`));
    }
    // The old derivation — color-mix over the raw primary — is gone from the
    // accent tokens: it could not check contrast.
    expect(css).not.toMatch(/--color-accent[a-z-]*:\s*color-mix/);
    expect(css).not.toMatch(/--color-accent[a-z-]*:\s*var\(--brand-primary\)/);
  });
});

describe("the surfaces this module assumes match tokens.css", () => {
  /**
   * THEME_SURFACES is a copy of tokens.css because the module is pure. This is
   * the pin: change a surface in the stylesheet and this fails, so the contrast
   * guarantee can never be quietly computed against the wrong ground.
   */
  const css = readFileSync(join(process.cwd(), "src/styles/tokens.css"), "utf8");
  const lightBlock = css.slice(0, css.indexOf("@media (prefers-color-scheme: dark)"));
  const darkBlock = css.slice(css.indexOf(':root[data-theme="dark"]'));

  const token = (block: string, name: string): string | undefined =>
    new RegExp(`${name}:\\s*(#[0-9a-fA-F]{6});`).exec(block)?.[1]?.toLowerCase();

  it("light", () => {
    expect(token(lightBlock, "--surface-default")).toBe(THEME_SURFACES.light.surfaceDefault);
    expect(token(lightBlock, "--surface-canvas")).toBe(THEME_SURFACES.light.surfaceCanvas);
    expect(token(lightBlock, "--text-default")).toBe(THEME_SURFACES.light.textDefault);
    expect(token(lightBlock, "--text-strong")).toBe(THEME_SURFACES.light.textStrong);
  });

  it("dark", () => {
    expect(token(darkBlock, "--surface-default")).toBe(THEME_SURFACES.dark.surfaceDefault);
    expect(token(darkBlock, "--surface-canvas")).toBe(THEME_SURFACES.dark.surfaceCanvas);
    expect(token(darkBlock, "--text-default")).toBe(THEME_SURFACES.dark.textDefault);
    expect(token(darkBlock, "--text-strong")).toBe(THEME_SURFACES.dark.textStrong);
  });
});

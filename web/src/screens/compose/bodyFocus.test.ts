import { readFileSync } from "node:fs";
import { resolve } from "node:path";

import { describe, expect, it } from "vitest";

import { contrastRatio } from "@muu/core/mail/labelPalette";

/**
 * The composer's body fills the card, so the product's 2px accent ring drew a
 * heavy ink frame around everything being written. It wears a hairline instead
 * — which is only acceptable while it can still be SEEN, so that is what is
 * pinned: an outline exists (WCAG 2.4.7) at 3:1 against the card in both themes
 * (1.4.11).
 */
describe("the composer body's focus ring", () => {
  const read = (path: string): string => readFileSync(resolve(process.cwd(), path), "utf8");
  const rule = /\.editable:focus-visible,\s*\.textarea:focus-visible \{([^}]*)\}/.exec(
    read("src/screens/compose/BodyEditor.module.css"),
  )?.[1];
  const tokens = read("src/styles/tokens.css");
  const light = tokens.slice(0, tokens.indexOf("@media (prefers-color-scheme: dark)"));
  const dark = tokens.slice(tokens.indexOf(':root[data-theme="dark"]'));
  const value = (block: string, name: string): string =>
    new RegExp(`${name}:\\s*(#[0-9a-f]{6});`).exec(block)?.[1] ?? "";

  it("is a hairline in a neutral, not the accent ring", () => {
    expect(rule).toMatch(
      /outline:\s*var\(--focus-ring-quiet-width\) solid var\(--focus-ring-quiet-color\);/,
    );
    expect(tokens).toContain("--focus-ring-quiet-width: 1px;");
    expect(tokens).toContain("--focus-ring-quiet-color: var(--text-muted);");
  });

  it("reads at 3:1 against the card it is drawn on, in both themes", () => {
    for (const block of [light, dark]) {
      for (const surface of ["--surface-default", "--surface-raised"]) {
        expect(
          contrastRatio(value(block, "--text-muted"), value(block, surface)),
        ).toBeGreaterThanOrEqual(3);
      }
    }
  });
});

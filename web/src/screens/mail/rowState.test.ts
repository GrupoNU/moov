import { readFileSync } from "node:fs";
import { resolve } from "node:path";

import { describe, expect, it } from "vitest";

/**
 * Pins the message row's STATE LAYER to the stylesheet (B-03, B-04, B-07).
 *
 * # Why static text rather than a render
 *
 * The same reason `paneGrid.test.ts` gives: jsdom performs no layout and no
 * cascade resolution worth trusting. `getComputedStyle` on a rendered row
 * returns the declared value of whichever rule the test happened to trigger,
 * not the one the browser would paint — so a rendered assertion passed all
 * along, for as long as each of these three defects shipped. The stylesheet is
 * the artefact that has to be right, so the stylesheet is what is asserted.
 *
 * # The three defects (side-by-side review, 2026-09-08)
 *
 *   - **B-03** the hovered row had no elevation: a `transition` on `box-shadow`
 *     was declared with no rule that ever set one, so the lift Gmail draws was
 *     an animation of nothing.
 *   - **B-04** the hover strip masked the date with a 1.5rem gradient instead of
 *     hiding it (leaving a stray character beside the icons) and anchored its
 *     right edge to a constant unrelated to the row's padding, which clipped
 *     the fourth icon at the denser row heights.
 *   - **B-07** every row was white, so read and unread differed only in font
 *     weight — Gmail tints the resting row and punches the unread one through
 *     it in white.
 */
describe("the message row's state layer", () => {
  const css = readFileSync(
    resolve(process.cwd(), "src/screens/mail/MessageList.module.css"),
    "utf8",
  );

  /** The body of the first rule whose selector is exactly `selector`. */
  const rule = (selector: string): string => {
    const escaped = selector.replace(/[.:]/g, "\\$&");
    const match = new RegExp(`(?:^|\\n)${escaped}\\s*\\{([^{}]*)\\}`).exec(css);
    expect(match, `no rule for ${selector}`).not.toBeNull();
    return match?.[1] ?? "";
  };

  it("tints the resting row and leaves unread on the default surface (B-07)", () => {
    expect(rule(".row")).toMatch(/background:\s*var\(--surface-sunken\)/);
    expect(rule(".unread")).toMatch(/background:\s*var\(--surface-default\)/);
  });

  it("keeps the unread contrast carried by weight as well as by surface (B-07)", () => {
    // Surface alone would be colour-only information. The weight rules predate
    // this change and must survive it.
    expect(css).toMatch(/\.unread \.senderText,\s*\n\.unread \.subject \{[^{}]*font-weight/);
  });

  it("lifts the hovered row with a shadow, a raised surface and a stacking context (B-03)", () => {
    const hover = rule(".row:hover");
    expect(hover).toMatch(/box-shadow:\s*var\(--shadow-sm\)/);
    // A DISTINCT surface from the resting tint, or hovering a read row would
    // change nothing at all — the collision B-07 created.
    expect(hover).toMatch(/background:\s*var\(--surface-raised\)/);
    // Without the stacking context the absolutely-positioned neighbours paint
    // over the blur and the shadow is invisible on three of its four sides.
    expect(hover).toMatch(/z-index:\s*[1-9]/);
  });

  it("declares the transition the lift animates (B-03)", () => {
    const row = rule(".row");
    expect(row).toContain("box-shadow var(--duration-fast)");
    expect(row).toContain("background var(--duration-fast)");
  });

  it("never shows the strip and the date in the same place (B-04)", () => {
    /*
     * The strip used to appear on `:focus-within` too while the date only gave
     * way on hover, so a row just clicked — focused, pointer gone — drew the
     * icons on top of the time. The two rules must name the same states.
     */
    const states = (target: string): readonly string[] =>
      [...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)]
        .filter(([, , body]) => (body ?? "").includes("opacity:"))
        .flatMap(([, selectors]) => (selectors ?? "").replace(/\/\*[\s\S]*?\*\//g, "").split(","))
        .map((selector) => selector.trim())
        .filter((selector) => selector.startsWith(".row:") && selector.endsWith(` ${target}`))
        .map((selector) => selector.slice(0, -target.length - 1))
        .sort();
    const strip = states(".hoverActions");
    expect(strip).toEqual([".row:focus-visible", ".row:has(:focus-visible)", ".row:hover"]);
    for (const hidden of [".date", ".attachIcon", ".mutedIcon"]) {
      expect(states(hidden), hidden).toEqual(strip);
    }
    // Focus left behind by a click is not a reason to reveal anything.
    expect(css).not.toContain(".row:focus-within .hoverActions");
    // Transparent, not removed: a screen reader on that row still has the date,
    // and the column keeps its width under the pointer.
    expect(css).not.toMatch(/\.date \{[^{}]*(visibility:\s*hidden|display:\s*none)/);
  });

  it("leaves no gradient mask behind the hover strip (B-04)", () => {
    // The mask is what produced the stray character: it can only ever be as
    // wide as it was authored, and dates are wider.
    expect(rule(".hoverActions")).not.toContain("linear-gradient");
    expect(css).not.toMatch(/\.(selected|checked) \.hoverActions \{[^{}]*linear-gradient/);
  });

  it("draws the conversation count as a bare number, not a chip (B-09)", () => {
    /*
     * Gmail writes "Google 2" with no background, no border and no pill shape.
     * The restraint is the design: the row already carries three chip-shaped
     * things (label chips, the unread dot, the star) and a fourth competes with
     * them for the reading that matters, which is the sender's name. The count
     * is a modifier ON that name, so it is styled like one.
     */
    const count = rule(".threadCount");
    expect(count).not.toMatch(/background:/);
    expect(count).not.toMatch(/border(?!-)/);
    expect(count).not.toMatch(/border-radius:/);
    // Tabular figures, so a column of counts does not shimmer as digits change
    // width — the same reason `.date` has them.
    expect(count).toMatch(/font-variant-numeric:\s*tabular-nums/);
  });

  it("bounds the preview's measure rather than letting it fill the row (B-08)", () => {
    /*
     * `flex: 1` let the preview take every spare pixel, which on a 2560px
     * display put text within a few pixels of the date — roughly 500px past
     * where Gmail stops. The bound is in `ch` because it is about how many
     * characters the eye scans, which is what moves when density changes the
     * font; a px bound would hold only at the width it was measured at.
     */
    const preview = rule(".preview");
    expect(preview).toMatch(/max-width:\s*\d+ch/);
    expect(preview).not.toMatch(/flex:\s*1\s*;/);
  });

  it("aligns the hover strip to the row's own padding (B-04)", () => {
    // A constant inset clipped the fourth icon wherever `--row-padding-x` was
    // smaller than it — which is every density below "default".
    expect(rule(".hoverActions")).toMatch(
      /right:\s*var\(--row-padding-x,\s*var\(--row-padding-x-fallback\)\)/,
    );
  });
});

/**
 * The selected row's TONE (Gmail's tonal trio).
 *
 * The pilot finding, comparing side by side: Gmail's accent appears in three
 * related tones — a very light tint on the selected row, a slightly stronger
 * one on the active folder pill, a tonal container on the compose button — and
 * ours came from `--color-accent-tint`, an alpha of the accent as INK. Two
 * consequences, both visible: a translucent row composited unpredictably over
 * whatever surface it happened to sit on, and a brand that configured a pastel
 * saw its rows in the deep tone its LINKS had to become for AA, never in the
 * colour it picked.
 *
 * The token is `--color-selected-row`, opaque and derived from the original
 * primary. jsdom resolves neither `var()` nor a cascade, so the stylesheet is
 * what is asserted — the same reasoning as the block above.
 */
describe("the selected row takes the faintest tonal container", () => {
  const css = readFileSync(
    resolve(process.cwd(), "src/screens/mail/MessageList.module.css"),
    "utf8",
  );
  const rule = (selector: string): string => {
    const escaped = selector.replace(/[.:]/g, "\\$&");
    const match = new RegExp(`(?:^|\\n)${escaped}\\s*\\{([^{}]*)\\}`).exec(css);
    expect(match, `no rule for ${selector}`).not.toBeNull();
    return match?.[1] ?? "";
  };

  it("paints selected and checked with the opaque row tone", () => {
    expect(rule(".selected")).toMatch(/background:\s*var\(--color-selected-row\)/);
    // A checked row is a DIFFERENT state from the focused one, but it is the
    // same accent tone: the two are told apart by the checkbox and the spine,
    // not by two unrelated colours.
    expect(rule(".checked")).toMatch(/background:\s*var\(--color-selected-row\)/);
  });

  it("steps hover up to the NEXT tone rather than inventing a fourth", () => {
    // `--color-active-pill` is the rail's tone. A hovered selected row and the
    // active folder then agree, which is what makes the three read as one
    // family instead of as three separate decisions.
    expect(rule(".selected:hover")).toMatch(/background:\s*var\(--color-active-pill\)/);
    expect(rule(".checked:hover")).toMatch(/background:\s*var\(--color-active-pill\)/);
  });

  it("leaves no alpha tint on the row states", () => {
    for (const selector of [".selected", ".selected:hover", ".checked", ".checked:hover"]) {
      expect(rule(selector), selector).not.toMatch(/var\(--color-accent-tint/);
    }
  });
});

/**
 * The narrow list: the reading pane open beside it, or a phone.
 *
 * The rule here declared three tracks for the five cells that are still shown,
 * so the subject wrapped below the row and was clipped away, and the checkbox
 * drifted with the length of the sender's name.
 */
describe("the row in a narrow column", () => {
  const css = readFileSync(
    resolve(process.cwd(), "src/screens/mail/MessageList.module.css"),
    "utf8",
  );
  /** Splits a track list on the spaces outside parentheses. */
  const tracks = (block: string): readonly string[] =>
    (/grid-template-columns:\s*([^;]+);/.exec(block)?.[1] ?? "").match(/(?:[^\s(]|\([^)]*\))+/g) ?? [];

  it("keeps one track per visible cell: only the avatar goes", () => {
    const narrow = css.slice(css.indexOf("@container (max-width: 620px)"));
    expect(narrow).toMatch(/\.avatar \{\s*display: none;/);
    expect(tracks(css.slice(css.indexOf(".row {")))).toHaveLength(6);
    expect(tracks(narrow)).toHaveLength(5);
  });
});

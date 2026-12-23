import { readFileSync } from "node:fs";
import { resolve } from "node:path";

import { describe, expect, it } from "vitest";

import { COMPOSER_FILLS_MEDIA, NARROW_MEDIA, PHONE_MEDIA } from "../../layout/useMediaQuery";

/**
 * The phone layout's rules, asserted on the stylesheets.
 *
 * Static text rather than a render, for the reason `paneGrid.test.ts` gives:
 * jsdom lays nothing out, so a rendered assertion passes whatever the CSS says.
 */
const read = (file: string): string =>
  readFileSync(resolve(process.cwd(), "src/screens", file), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");

/** Every declaration block for `selector`, joined. */
const rules = (css: string, selector: string): string =>
  [...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)]
    .filter(([, selectors]) => (selectors ?? "").split(",").some((one) => one.trim() === selector))
    .map(([, , body]) => body)
    .join("\n");

/** The text inside every `@media <query>` block. */
function media(css: string, query: string): string {
  let out = "";
  const head = `@media ${query} {`;
  for (let at = css.indexOf(head); at !== -1; at = css.indexOf(head, at + 1)) {
    let depth = 1;
    let end = at + head.length;
    for (; end < css.length && depth > 0; end++) {
      if (css[end] === "{") depth++;
      else if (css[end] === "}") depth--;
    }
    out += css.slice(at + head.length, end - 1);
  }
  return out;
}

describe("the phone shell", () => {
  const shell = read("mail/MailScreen.module.css");
  const phone = media(shell, PHONE_MEDIA);

  it("hides the rail in the grid at exactly the width the script swaps it for the drawer", () => {
    // Two numbers that drift apart are a band of widths with no folders at all.
    expect(rules(phone, ".body > .sidebar")).toContain("display: none");
    // And only there: unscoped, the same rule would empty the drawer.
    expect(rules(phone, ".sidebar")).not.toContain("display: none");
  });

  it("keeps the drawer off the list's full width, so there is a scrim to tap", () => {
    const drawer = rules(read("mail/NavDrawer.module.css"), ".drawer");
    expect(drawer).toMatch(/width:\s*min\(20rem, calc\(100vw - 3\.5rem\)\)/);
    expect(drawer).toContain("height: 100dvh");
  });

  it("scrolls inside the drawer without dragging the page behind it", () => {
    expect(rules(read("mail/NavDrawer.module.css"), ".content")).toContain("overscroll-behavior: contain");
  });

  it("clears the notch and the home indicator", () => {
    expect(rules(shell, ".shell")).toContain("env(safe-area-inset-bottom");
    expect(rules(read("mail/NavDrawer.module.css"), ".panel")).toContain("env(safe-area-inset-bottom");
  });

  it("leaves room after the last row for the floating Compose button", () => {
    expect(rules(shell, ".composeRoom")).toMatch(/--list-end-space:\s*[\d.]+rem/);
    expect(rules(read("mail/MessageList.module.css"), ".scroller")).toContain(
      "padding-bottom: var(--list-end-space, 0)",
    );
  });

  it("raises the undo bar over the floating Compose button", () => {
    expect(rules(phone, ".toastOverCompose")).toMatch(/bottom:/);
  });

  it("lets the Undo button be pressed, though the bar around it lets presses through", () => {
    expect(rules(shell, ".toast")).toContain("pointer-events: none");
    expect(rules(shell, ".toastUndo")).toContain("pointer-events: auto");
  });

  it("gives folders and labels finger-sized rows on a phone only", () => {
    for (const file of ["mail/MailboxList.module.css", "mail/LabelList.module.css"]) {
      expect(rules(media(read(file), PHONE_MEDIA), ".row")).toContain("min-height: 48px");
    }
  });

  it("sizes the full-screen composer to the visible viewport", () => {
    // `100vh` is the height WITHOUT the browser's bars: with them on screen the
    // card's top, and its close button, end up above the glass.
    const composer = media(read("compose/Composer.module.css"), "(max-width: 640px)");
    expect(rules(composer, ".form")).toContain("height: 100dvh");
  });

  it("wraps the composer's footer instead of pushing Discard off the screen", () => {
    const composer = media(read("compose/Composer.module.css"), "(max-width: 640px)");
    expect(rules(composer, ".footerLeft")).toContain("flex-wrap: wrap");
    expect(rules(composer, ".footerLeft")).toContain("min-width: 0");
  });

  it("never squeezes the inline reply under a long message", () => {
    // It clips its corners (`overflow: hidden`), so as a shrinkable flex item
    // its minimum height is 0, and a message taller than the pane took it there.
    const inline = rules(read("compose/Composer.module.css"), ".inline");
    expect(inline).toContain("overflow: hidden");
    expect(inline).toContain("flex: none");
  });

  it("lets the message use the phone's width, with the date on its own line", () => {
    const message = media(read("mail/ConversationMessage.module.css"), PHONE_MEDIA);
    expect(rules(message, ".messageBody")).toMatch(/padding:\s*0;/);
    expect(rules(message, ".expandedDate")).toContain("flex-basis: 100%");
  });

  it("gives the main controls a finger's 44px", () => {
    const sized: readonly (readonly [string, string, readonly string[]])[] = [
      ["mail/ListToolbar.module.css", PHONE_MEDIA, [".selectAll", ".caret", ".iconButton"]],
      ["mail/ReadingPane.module.css", PHONE_MEDIA, [".iconAction", ".close"]],
      ["mail/ConversationMessage.module.css", PHONE_MEDIA, [".messageIconAction"]],
      ["mail/ReplyRow.module.css", PHONE_MEDIA, [".pill"]],
      ["mail/ActionBar.module.css", NARROW_MEDIA, [".bar .action"]],
      ["compose/Composer.module.css", COMPOSER_FILLS_MEDIA, [".iconButton", ".discard", ".send"]],
      ["settings/SettingsPage.module.css", PHONE_MEDIA, [".back", ".tab"]],
    ];
    for (const [file, query, selectors] of sized) {
      const block = media(read(file), query);
      for (const selector of selectors) {
        expect(rules(block, selector), `${file} ${selector}`).toMatch(/height: 44px/);
      }
    }
  });

  it("widens the press and not the drawing where there is no room to grow", () => {
    const bar = media(read("mail/TopBar.module.css"), PHONE_MEDIA);
    // 36px + 4 + 4 and 32px + 6 + 6.
    expect(rules(bar, ".iconButton::before")).toContain("inset: -4px");
    expect(rules(bar, ".avatar::before")).toContain("inset: -6px");
  });

  it("does not let a company's name take the search box's place", () => {
    const bar = media(read("mail/TopBar.module.css"), "(max-width: 480px)");
    expect(rules(bar, ".left [data-brand-name]")).toContain("width: 1px");
    expect(rules(bar, ".left img")).toContain("max-width: 96px");
  });

  it("leaves the comparison in advanced search as wide as its words", () => {
    const options = media(read("mail/SearchOptions.module.css"), "(max-width: 40rem)");
    expect(rules(options, ".inline > .select:first-child")).toContain("flex: none");
  });
});

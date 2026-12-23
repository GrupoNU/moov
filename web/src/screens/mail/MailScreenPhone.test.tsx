import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import { PHONE_MEDIA, TOUCH_MEDIA } from "../../layout/useMediaQuery";
import { FakeMailServer, prepareMailShell, renderMailShell, resetMailShell } from "../../test/mailShell";

/**
 * The shell at phone width: the folder drawer and the floating Compose button.
 *
 * The bug these pin: the sidebar was `display: none` below 860px while the
 * menu button went on toggling its COLLAPSED state, so a phone had no folders,
 * no labels and no way to write a message.
 *
 * `matchMedia` is the seam. jsdom lays nothing out, so where the drawer and
 * the button land is asserted on the stylesheet (`phoneShell.test.ts`) and in
 * a real browser.
 */
let server: FakeMailServer;
const renderShell = (isPhone: boolean) =>
  renderMailShell(isPhone ? [PHONE_MEDIA, TOUCH_MEDIA] : [], "The first message");

const menuButton = () => screen.getByRole("button", { name: "Open the menu" });
const drawer = () => document.querySelector("dialog[id]:has([role=tree])");
const compose = () => screen.queryByRole("button", { name: "Compose" });

describe("the shell on a phone", () => {
  beforeEach(() => {
    server = new FakeMailServer({ e1: "The first message" });
    prepareMailShell(server);
  });

  afterEach(resetMailShell);

  it("opens the one sidebar as a drawer, and says so on the button", async () => {
    const user = await renderShell(true);
    expect(menuButton()).toHaveAttribute("aria-expanded", "false");
    expect(menuButton()).toHaveAttribute("aria-haspopup", "dialog");
    expect(menuButton().getAttribute("aria-controls")).toBe(drawer()?.id);
    // One folder list in the document, not a phone copy beside the rail's.
    expect(document.querySelectorAll("[role=tree]")).toHaveLength(1);

    await user.click(menuButton());
    expect(drawer()).toHaveAttribute("open");
    expect(menuButton()).toHaveAttribute("aria-expanded", "true");
  });

  it("goes to the folder chosen and closes", async () => {
    const user = await renderShell(true);
    await user.click(menuButton());
    await user.click(within(drawer() as HTMLElement).getByRole("link", { name: /Sent/ }));
    expect(window.location.pathname).toBe("/mail/sent");
    expect(drawer()).not.toHaveAttribute("open");
  });

  it("closes when the folder chosen is the one already on screen", async () => {
    const user = await renderShell(true);
    await user.click(menuButton());
    await user.click(within(drawer() as HTMLElement).getByRole("link", { name: /Inbox/ }));
    expect(drawer()).not.toHaveAttribute("open");
  });

  it("draws the drawer expanded even when the desktop rail was left collapsed", async () => {
    localStorage.setItem("muu.chrome.sidebarCollapsed", "1");
    await renderShell(true);
    expect(document.querySelector("[class*=treeCollapsed]")).toBeNull();
  });

  it("keeps mail shortcuts away from the list behind the drawer", async () => {
    const user = await renderShell(true);
    await user.click(menuButton());
    await user.keyboard("x");
    expect(document.querySelector("[aria-selected=true][role=row] input:checked")).toBeNull();
    expect(compose()).not.toBeNull();
  });

  it("offers a floating Compose over the list, and only there", async () => {
    const user = await renderShell(true);
    const button = compose() ?? expect.fail("no Compose button on a phone");
    // It sits over the list, not inside the closed drawer.
    expect(button.closest("main")).not.toBeNull();

    // Selecting: the bar over the list owns the screen's attention.
    await user.click(screen.getAllByRole("checkbox").at(-1)!);
    await waitFor(() => { expect(compose()).toBeNull(); });
    await user.click(screen.getAllByRole("checkbox").at(-1)!);
    await waitFor(() => { expect(compose()).not.toBeNull(); });

    // Reading.
    await user.click(screen.getByText("The first message"));
    await waitFor(() => { expect(window.location.pathname).toBe("/mail/inbox/e1"); });
    expect(compose()).toBeNull();
  });

  it("hides the floating Compose while composing", async () => {
    const user = await renderShell(true);
    await user.click(compose()!);
    await waitFor(() => { expect(document.querySelector("main [class*=floating]")).toBeNull(); });
  });

  it("has no Compose at all on a read-only mailbox", async () => {
    server.isReadOnly = true;
    await renderShell(true);
    expect(compose()).toBeNull();
  });

  it("has Settings at the foot of the drawer", async () => {
    const user = await renderShell(true);
    await user.click(menuButton());
    await user.click(within(drawer() as HTMLElement).getByRole("button", { name: "Settings" }));
    expect(window.location.pathname).toBe("/settings/general");
    expect(drawer()).not.toHaveAttribute("open");
  });

  it("leaves the reader by a back arrow at the start of its toolbar, and only by it", async () => {
    const user = await renderShell(true);
    await user.click(screen.getByText("The first message"));
    const back = await screen.findByRole("button", { name: "Back to the list" });
    expect(screen.getAllByRole("button", { name: "Back to the list" })).toHaveLength(1);
    const toolbar = back.closest<HTMLElement>("[role=toolbar]") ?? expect.fail("not in the toolbar");
    expect(within(toolbar).getAllByRole("button")[0]).toBe(back);
    // The toolbar is the reader's first row, over the subject.
    const subject = screen.getByRole("heading", { level: 1, name: /The first message/ });
    expect(toolbar.compareDocumentPosition(subject)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
  });

  it("names no key on the undo button of a device without one", async () => {
    const user = await renderShell(true);
    await user.click(screen.getAllByRole("checkbox").at(-1)!);
    await user.click(screen.getAllByRole("button", { name: "Archive" })[0]!);
    expect((await screen.findByRole("button", { name: /Undo/ })).textContent).toBe("Undo");
  });

  it("leaves the desktop alone: the button collapses the rail and nothing floats", async () => {
    const user = await renderShell(false);
    expect(drawer()).toBeNull();
    const button = screen.getByRole("button", { name: "Collapse the folder list" });
    expect(button).toHaveAttribute("aria-expanded", "true");
    expect(document.getElementById(button.getAttribute("aria-controls") ?? "")?.tagName).toBe("NAV");
    expect(screen.getAllByRole("button", { name: "Compose" })).toHaveLength(1);
    expect(compose()?.closest("nav")).not.toBeNull();

    await user.click(button);
    expect(screen.getByRole("button", { name: "Expand the folder list" })).toHaveAttribute("aria-expanded", "false");
    expect(localStorage.getItem("muu.chrome.sidebarCollapsed")).toBe("1");
  });
});

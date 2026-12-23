import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { beforeEach, describe, expect, it } from "vitest";

import { I18nProvider } from "../../i18n/I18nProvider";
import { NavDrawer } from "./NavDrawer";

/**
 * The phone's folder drawer.
 *
 * What is NOT asserted here, because jsdom does not implement it: the inert
 * page and the focus trap, both of which come from `showModal()`. They are
 * checked in a real browser; what is checked here is that the drawer IS a
 * modal dialog, and every way out of it.
 */
function Harness(): React.JSX.Element {
  const [isOpen, setOpen] = useState(false);
  return (
    <I18nProvider locale="en">
      <button type="button" onClick={() => { setOpen(true); }}>menu</button>
      <output>{isOpen ? "open" : "closed"}</output>
      <NavDrawer id="rail" settingsOpen={false} onOpenSettings={() => undefined} isOpen={isOpen} onClose={() => { setOpen(false); }} header="Aurora">
        <button type="button">Inbox</button>
        <button type="button" aria-current="page">Sent</button>
      </NavDrawer>
    </I18nProvider>
  );
}

const drawer = (): HTMLDialogElement =>
  document.querySelector<HTMLDialogElement>("dialog#rail") ?? expect.fail("no drawer");

describe("NavDrawer", () => {
  beforeEach(() => {
    window.history.replaceState(null, "", "/mail/inbox");
    render(<Harness />);
  });

  const open = async () => {
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "menu" }));
    expect(drawer().open).toBe(true);
    return user;
  };

  it("is a closed dialog until it is asked for, and has a name", () => {
    expect(drawer().open).toBe(false);
    expect(drawer()).toHaveAttribute("aria-label", "Mailboxes");
  });

  it("moves focus to the folder you are in", async () => {
    await open();
    expect(screen.getByRole("button", { name: "Sent" })).toHaveFocus();
  });

  it("closes from its button and gives focus back to the menu button", async () => {
    const user = await open();
    await user.click(screen.getByRole("button", { name: "Close the menu" }));
    expect(drawer().open).toBe(false);
    expect(screen.getByRole("button", { name: "menu" })).toHaveFocus();
  });

  it("closes on the scrim but not on a tap inside", async () => {
    await open();
    fireEvent.click(screen.getByText("Aurora"));
    expect(drawer().open).toBe(true);
    // A press on `::backdrop` is dispatched at the dialog itself.
    fireEvent.click(drawer());
    expect(drawer().open).toBe(false);
  });

  it("closes on Escape, which a modal dialog reports as `cancel`", async () => {
    await open();
    fireEvent(drawer(), new Event("cancel", { cancelable: true }));
    expect(drawer().open).toBe(false);
    expect(screen.getByRole("status")).toHaveTextContent("closed");
  });

  it("notices when the browser closes the dialog by itself (Android's Back)", async () => {
    await open();
    drawer().close();
    expect(await screen.findByText("closed")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "menu" })).toHaveFocus();
  });
});

import { act, render, screen, waitFor } from "@testing-library/react";
import { useState } from "react";
import { beforeEach, describe, expect, it } from "vitest";

import { useBackToClose } from "./overlayEntry";
import { RouterProvider, useRouter } from "./RouterProvider";
import { formatRoute } from "./routes";

/**
 * The browser's Back button closes an overlay instead of leaving the page.
 *
 * jsdom implements the session history, including the asynchronous `popstate`
 * that `history.back()` produces, so these run against the real thing.
 */
function Harness(): React.JSX.Element {
  const { route, navigate } = useRouter();
  const [isOpen, setOpen] = useState(false);
  useBackToClose(isOpen, () => {
    setOpen(false);
  });
  return (
    <>
      <output>{`${formatRoute(route)} ${isOpen ? "open" : "closed"}`}</output>
      <button type="button" onClick={() => { setOpen(true); }}>open</button>
      <button type="button" onClick={() => { setOpen(false); }}>close</button>
      <button
        type="button"
        onClick={() => {
          setOpen(false);
          navigate({ kind: "starred" });
        }}
      >
        choose
      </button>
    </>
  );
}

const press = (name: string): void => {
  act(() => {
    screen.getByRole("button", { name }).click();
  });
};
const status = (): string | null => screen.getByRole("status").textContent;

describe("useBackToClose", () => {
  beforeEach(() => {
    window.history.pushState(null, "", "/mail/inbox");
    render(
      <RouterProvider>
        <Harness />
      </RouterProvider>,
    );
  });

  it("closes the overlay on Back and stays on the same page", async () => {
    press("open");
    expect(status()).toBe("/mail/inbox open");

    window.history.back();
    await waitFor(() => { expect(status()).toBe("/mail/inbox closed"); });
    expect(window.location.pathname).toBe("/mail/inbox");
  });

  it("leaves no extra history entry when closed any other way", async () => {
    const before = window.history.length;
    press("open");
    expect(window.history.length).toBe(before + 1);
    press("close");
    // The overlay's own entry is popped, so the next Back leaves the page.
    await waitFor(() => { expect(window.history.state).toBeNull(); });
    expect(status()).toBe("/mail/inbox closed");
  });

  it("puts the chosen destination in the overlay's place, so Back skips the overlay", async () => {
    press("open");
    const during = window.history.length;
    press("choose");
    expect(status()).toBe("/starred closed");
    expect(window.history.length).toBe(during);

    window.history.back();
    await waitFor(() => { expect(status()).toBe("/mail/inbox closed"); });
  });
});

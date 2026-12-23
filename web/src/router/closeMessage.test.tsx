import { act, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";

import { RouterProvider, useRouter } from "./RouterProvider";
import { formatRoute, withMessage } from "./routes";

/**
 * Closing a message UNDOES opening it, in the browser's history too.
 *
 * It used to navigate to the list, so Back reopened the message just closed.
 */
function Harness(): React.JSX.Element {
  const { route, navigate, closeMessage } = useRouter();
  const go = (to: Parameters<typeof navigate>[0]) => () => { navigate(to); };
  return (
    <>
      <output>{formatRoute(route)}</output>
      <button type="button" onClick={go(withMessage(route, "e1"))}>open 1</button>
      <button type="button" onClick={go(withMessage(route, "e2"))}>open 2</button>
      <button type="button" onClick={go({ kind: "starred" })}>starred</button>
      <button type="button" onClick={closeMessage}>close</button>
      <button type="button" onClick={() => { closeMessage(); navigate({ kind: "starred" }); }}>close and leave</button>
    </>
  );
}

const press = (name: string): void => {
  act(() => { screen.getByRole("button", { name }).click(); });
};
const at = (url: string) =>
  waitFor(() => {
    expect(screen.getByRole("status").textContent).toBe(url);
    expect(`${window.location.pathname}${window.location.search}`).toBe(url);
  });
const start = (url: string): void => {
  window.history.pushState(null, "", url);
  render(<RouterProvider><Harness /></RouterProvider>);
};

describe("closeMessage", () => {
  beforeEach(() => {
    window.history.pushState(null, "", "/before");
  });

  it("goes back to the list, and Back then goes to where the person was before it", async () => {
    window.history.pushState(null, "", "/mail/sent");
    start("/mail/inbox?p=3");
    press("open 1");
    await at("/mail/inbox/e1?p=3");
    press("close");
    await at("/mail/inbox?p=3");
    window.history.back();
    await at("/mail/sent");
  });

  it("goes back over every message read on the way", async () => {
    window.history.pushState(null, "", "/mail/sent");
    start("/mail/inbox");
    press("open 1");
    press("open 2");
    await at("/mail/inbox/e2");
    press("close");
    await at("/mail/inbox");
    window.history.back();
    await at("/mail/sent");
  });

  it("puts the list in the message's place when the message came from a link", async () => {
    window.history.pushState(null, "", "/mail/sent");
    start("/mail/inbox/e1");
    press("close");
    await at("/mail/inbox");
    window.history.back();
    await at("/mail/sent");
  });

  it("still works after the browser's own Back into a message", async () => {
    start("/mail/inbox");
    press("open 1");
    press("starred");
    window.history.back();
    await at("/mail/inbox/e1");
    press("close");
    await at("/mail/inbox");
  });

  it("does not lose a navigation asked for in the same breath", async () => {
    start("/mail/inbox");
    press("open 1");
    press("close and leave");
    await at("/starred");
    window.history.back();
    await at("/mail/inbox");
  });
});

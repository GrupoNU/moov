import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { PopupMenu } from "./PopupMenu";

/**
 * The menu stays on the screen.
 *
 * It opens from its button's left edge, so a button near the right of a phone
 * put most of the menu past the glass: "Reply all" read "Rep". jsdom has no
 * layout, so the two measurements the component takes are supplied.
 */
async function openAt(left: number, width: number, viewport: number): Promise<string> {
  vi.spyOn(document.documentElement, "clientWidth", "get").mockReturnValue(viewport);
  vi.spyOn(HTMLUListElement.prototype, "getBoundingClientRect").mockReturnValue(
    new DOMRect(left, 0, width, 100),
  );
  render(
    <PopupMenu label="More" disabled={false} triggerClassName="" triggerContent="...">
      {() => <li role="none"><button type="button" role="menuitem">Reply all</button></li>}
    </PopupMenu>,
  );
  await userEvent.click(screen.getByRole("button", { name: "More" }));
  return screen.getByRole("menu").style.left;
}

describe("PopupMenu", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("stays at its button when there is room", async () => {
    expect(await openAt(100, 208, 1200)).toBe("");
  });

  it("moves left by what does not fit, keeping a margin", async () => {
    // 330 + 208 = 538, and the last usable pixel is 360 - 8.
    expect(await openAt(330, 208, 360)).toBe("-186px");
  });

  it("never leaves by the left edge instead", async () => {
    expect(await openAt(40, 400, 360)).toBe("-32px");
  });
});

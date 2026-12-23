import { act, createEvent, fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { I18nProvider } from "../../i18n/I18nProvider";
import type { Label } from "@muu/core/mail/labelStore";
import { DEFAULT_PREFS, STACKED_MAX_WIDTH, stackedRow, type Prefs } from "@muu/core/mail/prefs";
import { PrefsProvider } from "../../mail/PrefsProvider";
import { groupByThread } from "@muu/core/mail/threading";
import { KEYWORD_SEEN, type Email } from "@muu/core/mail/types";
import { MessageList } from "./MessageList";

/**
 * The list at phone width: stacked rows, and selecting by touch.
 *
 * jsdom measures every element as 0 wide, so the width is stubbed; what the
 * layout LOOKS like is checked in a browser. What is pinned here is what a
 * screenshot cannot show: the maths, the semantics, and the gestures.
 */

let width = 0;
beforeEach(() => {
  width = 390;
  vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockImplementation(() => width);
});
afterEach(() => {
  vi.useRealTimers();
});

const labels: readonly Label[] = ["work", "home", "tax"].map((name) => ({
  keyword: `$label:${name}`,
  name,
  colorId: "amber",
  visibility: "show",
}));

function email(id: string, overrides: Partial<Email> = {}): Email {
  return {
    id,
    threadId: `t-${id}`,
    mailboxIds: { inbox: true },
    keywords: { [KEYWORD_SEEN]: true },
    subject: `Subject ${id}`,
    preview: `Preview ${id}`,
    from: [{ name: `Sender ${id}`, email: `${id}@example.com` }],
    receivedAt: "2026-08-20T10:00:00Z",
    ...overrides,
  };
}

function setup(
  prefs: Partial<Prefs> = {},
  props: Partial<React.ComponentProps<typeof MessageList>> = {},
) {
  const handlers = {
    onOpen: vi.fn(),
    onSelect: vi.fn(),
    onToggleSelect: vi.fn(),
    onRowToggleFlag: vi.fn(),
  };
  const view = render(
    <I18nProvider locale="en">
      <PrefsProvider
        client={undefined}
        session={undefined}
        accountId=""
        initialPrefs={{ ...DEFAULT_PREFS, ...prefs }}
      >
        <MessageList
          listKey="k"
          groups={groupByThread([email("a"), email("b"), email("c")])}
          selectedId={undefined}
          isLoading={false}
          empty={<p>empty</p>}
          {...handlers}
          {...props}
        />
      </PrefsProvider>
    </I18nProvider>,
  );
  const list = view.container.querySelector("[data-layout]");
  return { ...handlers, view, list, rows: () => screen.getAllByRole("row") };
}

/** jsdom has no PointerEvent fields; the type is what the code reads. */
function pointer(
  type: "pointerDown" | "pointerMove" | "pointerUp" | "click",
  target: Element,
  init: { pointerType?: string; clientX?: number; clientY?: number } = {},
): void {
  const { pointerType = "touch", ...rest } = init;
  const event = createEvent[type](target, rest);
  Object.defineProperty(event, "pointerType", { value: pointerType });
  for (const [key, value] of Object.entries(rest)) {
    Object.defineProperty(event, key, { value });
  }
  fireEvent(target, event);
}

describe("which layout a list takes", () => {
  it("stacks at phone widths and stays on one line above them, by the LIST's width", () => {
    for (const [px, layout] of [
      [360, "stacked"],
      [430, "stacked"],
      [STACKED_MAX_WIDTH, "stacked"],
      [STACKED_MAX_WIDTH + 1, "line"],
      [0, "line"],
    ] as const) {
      width = px;
      const { list, view } = setup();
      expect(list, String(px)).toHaveAttribute("data-layout", layout);
      view.unmount();
    }
  });

  it("divides by the height it draws, in every density, with and without snippets", () => {
    for (const density of ["compact", "default", "comfortable"] as const) {
      for (const showSnippets of [true, false]) {
        const { list, rows, view } = setup({ density, showSnippets });
        const { rowHeight, lines } = stackedRow(density, showSnippets);
        expect((list as HTMLElement).style.getPropertyValue("--row-height")).toBe(`${String(rowHeight)}px`);
        expect((list as HTMLElement).style.getPropertyValue("--row-lines")).toBe(String(lines));
        expect(screen.getByRole("grid").style.height).toBe(`${String(3 * rowHeight)}px`);
        rows().forEach((row, index) => {
          expect(row.style.transform).toBe(`translateY(${String(index * rowHeight)}px)`);
        });
        // A line that is not there is not read aloud either.
        expect(screen.queryAllByText(/^Preview/)).toHaveLength(lines === 3 ? 3 : 0);
        view.unmount();
      }
    }
  });

  it("gives a search match its line even with previews off", () => {
    const { list } = setup(
      { showSnippets: false },
      { snippets: new Map([["a", { emailId: "a", subject: undefined, preview: "<mark>hit</mark>" }]]) },
    );
    expect(list).toHaveAttribute("data-lines", "3");
    expect(screen.getByText("hit")).toBeInTheDocument();
  });

  it("keeps the same message on top when the row height changes", () => {
    const emails = Array.from({ length: 100 }, (_, i) => email(String(i)));
    let resize = (): void => undefined;
    vi.stubGlobal(
      "ResizeObserver",
      class {
        constructor(callback: () => void) {
          resize = callback;
        }
        observe = vi.fn();
        disconnect = vi.fn();
      },
    );
    const { list } = setup({}, { groups: groupByThread(emails) });
    const scroller = list!.querySelector("[aria-busy]")!;
    const stackedHeight = stackedRow("default", true).rowHeight;
    scroller.scrollTop = 20 * stackedHeight;
    fireEvent.scroll(scroller);
    width = 900;
    act(() => {
      resize();
    });
    expect(list).toHaveAttribute("data-layout", "line");
    expect(scroller.scrollTop).toBe(20 * 40);
    vi.unstubAllGlobals();
  });
});

describe("the stacked row for a keyboard and a screen reader", () => {
  it("keeps the grid, the row numbers and a named checkbox on every row", async () => {
    const { rows, onToggleSelect, onOpen } = setup();
    expect(screen.getByRole("grid")).toHaveAttribute("aria-rowcount", "3");
    rows().forEach((row, index) => {
      expect(row).toHaveAttribute("aria-rowindex", String(index + 1));
      expect(within(row).getByRole("checkbox", { name: "Select this conversation" })).toBeInTheDocument();
      expect(within(row).getAllByRole("gridcell").length).toBeGreaterThanOrEqual(5);
    });
    const user = userEvent.setup();
    const first = rows()[0]!;
    act(() => {
      within(first).getByRole("checkbox").focus();
    });
    await user.keyboard(" ");
    expect(onToggleSelect).toHaveBeenCalledTimes(1);
    expect(onOpen).not.toHaveBeenCalled();
    act(() => {
      first.focus();
    });
    await user.keyboard("{Enter}");
    expect(onOpen).toHaveBeenCalledTimes(1);
  });

  it("shows one label and a count, not a button, and still names them all", () => {
    const keywords = Object.fromEntries([KEYWORD_SEEN, ...labels.map((l) => l.keyword)].map((k) => [k, true]));
    setup({}, { groups: groupByThread([email("a", { keywords })]), labels, onSelectLabel: vi.fn() });
    const row = screen.getByRole("row");
    expect(within(row).getByText("work")).toBeInTheDocument();
    expect(within(row).queryByRole("button", { name: "work" })).not.toBeInTheDocument();
    expect(within(row).queryByText("home")).not.toBeInTheDocument();
    expect(within(row).getByText(/work, home, tax/)).toHaveClass("visually-hidden");
  });
});

describe("selecting by touch, with no hover anywhere", () => {
  it("selects with a tap on the avatar, which is the checkbox, and does not open", async () => {
    const { rows, onToggleSelect, onOpen } = setup();
    await userEvent.setup().click(within(rows()[1]!).getByRole("checkbox"));
    expect(onToggleSelect).toHaveBeenCalledTimes(1);
    expect(onOpen).not.toHaveBeenCalled();
  });

  it("selects with a long press, and swallows the click that ends it", () => {
    vi.useFakeTimers();
    const { rows, onToggleSelect, onOpen } = setup();
    const row = rows()[0]!;
    pointer("pointerDown", row, { clientX: 10, clientY: 10 });
    vi.advanceTimersByTime(500);
    expect(onToggleSelect).toHaveBeenCalledTimes(1);
    pointer("pointerUp", row);
    pointer("click", row);
    expect(onOpen).not.toHaveBeenCalled();
    // The next tap is an ordinary one.
    pointer("pointerDown", row);
    pointer("pointerUp", row);
    pointer("click", row);
    expect(onOpen).toHaveBeenCalledTimes(1);
  });

  it("does not select while scrolling, on a short tap, with a mouse, or on the star", () => {
    vi.useFakeTimers();
    const { rows, onToggleSelect } = setup();
    const row = rows()[0]!;
    pointer("pointerDown", row, { clientX: 10, clientY: 10 });
    pointer("pointerMove", row, { clientX: 10, clientY: 40 });
    vi.advanceTimersByTime(1000);
    pointer("pointerDown", row, { clientX: 10, clientY: 10 });
    vi.advanceTimersByTime(200);
    pointer("pointerUp", row);
    vi.advanceTimersByTime(1000);
    pointer("pointerDown", row, { clientX: 10, clientY: 10, pointerType: "mouse" });
    vi.advanceTimersByTime(1000);
    pointer("pointerDown", within(row).getByRole("button"), { clientX: 10, clientY: 10 });
    vi.advanceTimersByTime(1000);
    expect(onToggleSelect).not.toHaveBeenCalled();
  });

  it("adds rows with a tap once something is selected, but a mouse still opens", () => {
    const { list, rows, onToggleSelect, onOpen } = setup({}, { selectedIds: new Set(["t-a"]) });
    expect(list).toHaveAttribute("data-selecting", "true");
    pointer("click", rows()[1]!);
    expect(onToggleSelect).toHaveBeenCalledTimes(1);
    expect(onOpen).not.toHaveBeenCalled();
    pointer("click", rows()[1]!, { pointerType: "mouse" });
    expect(onOpen).toHaveBeenCalledTimes(1);
  });
});

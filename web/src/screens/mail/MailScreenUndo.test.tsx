import { screen, waitFor, within } from "@testing-library/react";
import { readdirSync, readFileSync } from "node:fs";
import { resolve } from "node:path";
import type { UserEvent } from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import { FakeMailServer, FOLDERS, prepareMailShell, renderMailShell, resetMailShell } from "../../test/mailShell";

/**
 * Undo, by the path a person takes.
 *
 * Undo had never worked and every test was green: the pieces were tested (the
 * inverse is computed, the offer expires) and nothing pressed the button and
 * looked at what left the browser. So these do only that. Each asserts the
 * REQUEST, and then that the message is back in the list.
 */
let server: FakeMailServer;

const row = (subject: string): HTMLElement =>
  screen.getByText(subject).closest<HTMLElement>("[role=row]") ?? expect.fail(`no row for ${subject}`);

const tick = async (user: UserEvent, subjects: readonly string[]): Promise<void> => {
  for (const subject of subjects) await user.click(within(row(subject)).getByRole("checkbox"));
};

/** The verb in the selection bar, which is the first of its name on screen. */
const bar = async (user: UserEvent, name: string): Promise<void> => {
  await user.click(within(screen.getAllByRole("toolbar")[0]!).getByRole("button", { name }));
};

const ACTIONS: readonly {
  readonly name: string;
  readonly lands: string;
  readonly act: (user: UserEvent) => Promise<void>;
}[] = [
  { name: "archive", lands: FOLDERS.archive, act: (user) => bar(user, "Archive") },
  { name: "delete", lands: FOLDERS.trash, act: (user) => bar(user, "Move to Trash") },
  { name: "spam", lands: FOLDERS.junk, act: (user) => bar(user, "Report spam") },
  {
    name: "move",
    lands: FOLDERS.custom,
    act: async (user) => {
      await bar(user, "Move to folder");
      await user.click(screen.getByRole("menuitem", { name: "Suppliers" }));
    },
  },
];

const WAYS: readonly { readonly name: string; readonly undo: (user: UserEvent) => Promise<void> }[] = [
  {
    name: "the button",
    undo: async (user) => { await user.click(await screen.findByRole("button", { name: /^Undo/ })); },
  },
  {
    name: "z",
    undo: async (user) => {
      await screen.findByRole("button", { name: /^Undo/ });
      await user.keyboard("z");
    },
  },
];

describe("Undo sends the messages back", () => {
  beforeEach(() => {
    server = new FakeMailServer({ e1: "First", e2: "Second", e3: "Third" });
    prepareMailShell(server);
  });

  afterEach(resetMailShell);

  const cases = ACTIONS.flatMap((action) => WAYS.map((way) => ({ action, way })));

  it.each(cases)("$action.name, by $way.name", async ({ action, way }) => {
    const user = await renderMailShell([], "First");
    await tick(user, ["Second"]);
    await action.act(user);
    await waitFor(() => { expect(screen.queryByText("Second")).toBeNull(); });
    expect(server.folderOf.e2).toBe(action.lands);

    await way.undo(user);
    await screen.findByText("Second");
    expect(server.sets).toHaveLength(2);
    expect(server.sets[1]).toEqual({ update: { e2: { mailboxIds: { [FOLDERS.inbox]: true } } } });
  });

  it.each(cases)("$action.name of several, by $way.name", async ({ action, way }) => {
    const user = await renderMailShell([], "First");
    await tick(user, ["First", "Third"]);
    await action.act(user);
    await waitFor(() => { expect(screen.queryByText("First")).toBeNull(); });

    await way.undo(user);
    await screen.findByText("First");
    await screen.findByText("Third");
    const back = { mailboxIds: { [FOLDERS.inbox]: true } };
    expect(server.sets.slice(1)).toEqual([{ update: { e1: back, e3: back } }]);
    expect(server.folderOf.e2).toBe(FOLDERS.inbox);
  });

  it("from the reader too, after it has gone back to the list", async () => {
    const user = await renderMailShell([], "First");
    await user.click(screen.getByText("Second"));
    await screen.findByText("The body.");
    await user.keyboard("e");
    await waitFor(() => { expect(server.folderOf.e2).toBe(FOLDERS.archive); });
    await user.click(await screen.findByRole("button", { name: /^Undo/ }));
    await waitFor(() => { expect(server.folderOf.e2).toBe(FOLDERS.inbox); });
  });

  it("only once: a second press sends nothing", async () => {
    const user = await renderMailShell([], "First");
    await tick(user, ["Second"]);
    await bar(user, "Archive");
    await user.click(await screen.findByRole("button", { name: /^Undo/ }));
    await screen.findByText("Second");
    await user.keyboard("z");
    expect(server.sets).toHaveLength(2);
  });
});

/**
 * The other half of the bug, which jsdom can see only in the text of the CSS:
 * a container that lets presses through takes its buttons with it.
 */
describe("containers that ignore the pointer", () => {
  it("are only the ones checked by hand", () => {
    // A new entry here must hold no control, or give the pointer back to it.
    const root = resolve(process.cwd(), "src");
    const files = readdirSync(root, { recursive: true, encoding: "utf8" }).filter((file) => file.endsWith(".css"));
    const found = files.flatMap((file) => {
      const css = readFileSync(resolve(root, file), "utf8")
        .replace(/\/\*[\s\S]*?\*\//g, "");
      return [...css.matchAll(/([^{}]+)\{[^{}]*pointer-events:\s*none[^{}]*\}/g)].map(([, one]) => (one ?? "").trim());
    });
    expect(found.sort()).toEqual([
      ".toast", // gives it back to `.toastUndo`
      ".region", // the connection pill: words only
      ".searchIcon", // a drawing over the field
      ".tabsMore", // the settings tabs' "there is more" arrow
      ".switchTrack", // a drawing under the real checkbox
    ].sort());
  });
});

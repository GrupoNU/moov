import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { AuthProvider } from "../../auth/AuthProvider";
import { I18nProvider } from "../../i18n/I18nProvider";
import { PHONE_MEDIA } from "../../layout/useMediaQuery";
import { PrefsProvider } from "../../mail/PrefsProvider";
import { DEFAULT_PREFS } from "@muu/core/mail/prefs";
import { OfflineProvider } from "../../offline/OfflineProvider";
import { RouterProvider } from "../../router/RouterProvider";
import { MailScreen } from "./MailScreen";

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
const ACCOUNT = "acct-1";
const mailbox = (id: string, name: string, role: string | null) => ({
  id, name, role, parentId: null, sortOrder: 1, totalEmails: 1, unreadEmails: 0,
  totalThreads: 1, unreadThreads: 0, myRights: {}, isSubscribed: true,
});
const MAILBOXES = [
  mailbox("mb-inbox", "INBOX", "inbox"), mailbox("mb-sent", "Sent", "sent"),
  mailbox("mb-archive", "Archive", "archive"),
];
const EMAIL = {
  id: "e1", threadId: "t1", mailboxIds: { "mb-inbox": true }, keywords: { $seen: true },
  subject: "The first message", preview: "Preview", size: 1, hasAttachment: false,
  from: [{ name: "Ana", email: "ana@example.test" }],
  to: [{ name: null, email: "muu-test@example.test" }],
  receivedAt: "2026-08-30T10:00:00Z",
};

let isReadOnly = false;
/** Where the one message is, as the server sees it. */
let emailMailbox = "mb-inbox";

function respond(name: string, args: Record<string, unknown>): Record<string, unknown> {
  const base = { accountId: ACCOUNT, state: "s", notFound: [] };
  switch (name) {
    case "Mailbox/get":
      return { ...base, list: MAILBOXES };
    case "Email/query": {
      const { inMailbox } = (args.filter ?? {}) as { inMailbox?: string };
      const ids = inMailbox === undefined || inMailbox === emailMailbox ? ["e1"] : [];
      return { accountId: ACCOUNT, queryState: "q", ids, position: 0, total: ids.length };
    }
    case "Email/set": {
      const update = args.update as Record<string, { mailboxIds?: Record<string, true> }>;
      const [moved] = Object.keys(update.e1?.mailboxIds ?? {});
      if (moved !== undefined) emailMailbox = moved;
      return { accountId: ACCOUNT, oldState: "s", newState: "s2", updated: { e1: null } };
    }
    case "Email/get":
      return {
        ...base,
        list: Array.isArray(args.ids) && args.ids.length === 0 ? [] : [{
          ...EMAIL,
          mailboxIds: { [emailMailbox]: true },
          bodyValues: { 1: { value: "The body.", isEncodingProblem: false, isTruncated: false } },
          textBody: [{ partId: "1", type: "text/plain" }],
          htmlBody: [],
        }],
      };
    case "Thread/get":
      return { ...base, list: [{ id: "t1", emailIds: ["e1"] }] };
    default:
      return { ...base, list: [] };
  }
}

function fakeFetch(input: RequestInfo | URL, init?: RequestInit): Promise<Response> {
  const url = input instanceof Request ? input.url : String(input);
  const json = (body: unknown) => Promise.resolve(new Response(JSON.stringify(body)));
  if (url.includes("/.well-known/jmap")) {
    const capabilities = { "urn:ietf:params:jmap:core": {}, "urn:ietf:params:jmap:mail": {} };
    return json({
      capabilities,
      accounts: {
        [ACCOUNT]: {
          name: "muu-test@example.test", isPersonal: true, isReadOnly,
          accountCapabilities: { "urn:ietf:params:jmap:mail": {} },
        },
      },
      primaryAccounts: { "urn:ietf:params:jmap:mail": ACCOUNT },
      username: "muu-test@example.test",
      apiUrl: "http://localhost/jmap/api",
      downloadUrl: "http://localhost/d/{accountId}/{blobId}/{name}",
      uploadUrl: "http://localhost/u/{accountId}",
      eventSourceUrl: "http://localhost/jmap/events",
      state: "s1",
    });
  }
  if (url.includes("/jmap/api")) {
    const body = JSON.parse(typeof init?.body === "string" ? init.body : "{}") as {
      methodCalls?: [string, Record<string, unknown>, string][];
    };
    return json({
      methodResponses: (body.methodCalls ?? []).map(([name, args, id]) => [name, respond(name, args), id]),
      sessionState: "s1",
    });
  }
  return json({});
}

class StubEventSource {
  static readonly CLOSED = 2;
  readonly readyState = 0;
  addEventListener(): void { return undefined; }
  removeEventListener(): void { return undefined; }
  close(): void { return undefined; }
}

async function renderShell(isPhone: boolean) {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: query === PHONE_MEDIA && isPhone,
    media: query,
    addEventListener: () => undefined,
    removeEventListener: () => undefined,
  }));
  render(
    <I18nProvider locale="en">
      <AuthProvider>
        <RouterProvider>
          <PrefsProvider client={undefined} session={undefined} accountId={ACCOUNT} initialPrefs={DEFAULT_PREFS}>
            <OfflineProvider accountId={ACCOUNT}>
              <MailScreen />
            </OfflineProvider>
          </PrefsProvider>
        </RouterProvider>
      </AuthProvider>
    </I18nProvider>,
  );
  await screen.findByText("The first message", undefined, { timeout: 5000 });
  return userEvent.setup();
}

const menuButton = () => screen.getByRole("button", { name: "Open the menu" });
const drawer = () => document.querySelector("dialog[id]:has([role=tree])");
const compose = () => screen.queryByRole("button", { name: "Compose" });

describe("the shell on a phone", () => {
  beforeEach(() => {
    isReadOnly = false;
    emailMailbox = "mb-inbox";
    localStorage.clear();
    window.sessionStorage.setItem(
      "muu.session.v1",
      JSON.stringify({ username: "muu-test@example.test", password: "secret" }),
    );
    vi.stubGlobal("fetch", vi.fn(fakeFetch));
    vi.stubGlobal("EventSource", StubEventSource);
    window.history.pushState(null, "", "/mail/inbox");
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    window.sessionStorage.clear();
  });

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
    isReadOnly = true;
    await renderShell(true);
    expect(compose()).toBeNull();
  });

  it("undoes an archive from the bar, although the message has left the list", async () => {
    const user = await renderShell(true);
    await user.click(screen.getAllByRole("checkbox").at(-1)!);
    await user.click(screen.getAllByRole("button", { name: "Archive" })[0]!);
    const undo = await screen.findByRole("button", { name: /Undo/ });
    await waitFor(() => { expect(screen.queryByText("The first message")).toBeNull(); });
    expect(emailMailbox).toBe("mb-archive");

    await user.click(undo);
    await screen.findByText("The first message");
    expect(emailMailbox).toBe("mb-inbox");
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

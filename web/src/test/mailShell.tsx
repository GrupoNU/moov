import { render, screen } from "@testing-library/react";
import userEvent, { type UserEvent } from "@testing-library/user-event";
import { vi } from "vitest";

import { AuthProvider } from "../auth/AuthProvider";
import { I18nProvider } from "../i18n/I18nProvider";
import { PrefsProvider } from "../mail/PrefsProvider";
import { DEFAULT_PREFS } from "@muu/core/mail/prefs";
import { OfflineProvider } from "../offline/OfflineProvider";
import { RouterProvider } from "../router/RouterProvider";
import { MailScreen } from "../screens/mail/MailScreen";

/**
 * The whole mail screen over a server that REMEMBERS.
 *
 * A move changes which folder answers for the message, so a test can press a
 * button and then ask the two questions that matter: what was sent, and where
 * the message ended up. A fake that always says yes with the same list cannot
 * tell a working Undo from one that sends nothing.
 *
 * The seam is the network, for the reason `MailScreen.test.tsx` gives.
 */
const ACCOUNT = "acct-1";
const ME = "muu-test@example.test";

export const FOLDERS = {
  inbox: "mb-inbox",
  sent: "mb-sent",
  archive: "mb-archive",
  junk: "mb-junk",
  trash: "mb-trash",
  custom: "mb-suppliers",
} as const;

const folder = (id: string, name: string, role: string | null) => ({
  id, name, role, parentId: null, sortOrder: 1, totalEmails: 1, unreadEmails: 0,
  totalThreads: 1, unreadThreads: 0, myRights: { mayAddItems: true }, isSubscribed: true,
});
const MAILBOXES = [
  folder(FOLDERS.inbox, "INBOX", "inbox"),
  folder(FOLDERS.sent, "Sent", "sent"),
  folder(FOLDERS.archive, "Archive", "archive"),
  folder(FOLDERS.junk, "Junk", "junk"),
  folder(FOLDERS.trash, "Trash", "trash"),
  folder(FOLDERS.custom, "Suppliers", null),
];

/** One `Email/set` as it left the browser. */
export interface SetCall {
  readonly update?: Readonly<Record<string, unknown>>;
  readonly destroy?: readonly string[];
}

export class FakeMailServer {
  isReadOnly = false;
  /** Which folder each message is in. */
  readonly folderOf: Record<string, string>;
  /** Every `Email/set`, in order. */
  readonly sets: SetCall[] = [];

  constructor(private readonly subjects: Readonly<Record<string, string>>) {
    this.folderOf = Object.fromEntries(Object.keys(subjects).map((id) => [id, FOLDERS.inbox]));
  }

  private readonly email = (id: string) => ({
    id, threadId: `t-${id}`, mailboxIds: { [this.folderOf[id] ?? ""]: true },
    keywords: { $seen: true }, subject: this.subjects[id], preview: "Preview", size: 1,
    hasAttachment: false, from: [{ name: "Ana", email: "ana@example.test" }],
    to: [{ name: null, email: ME }], receivedAt: "2026-08-30T10:00:00Z",
    bodyValues: { 1: { value: "The body.", isEncodingProblem: false, isTruncated: false } },
    textBody: [{ partId: "1", type: "text/plain" }], htmlBody: [],
  });

  private lastIds: readonly string[] = [];

  private set(args: SetCall): Record<string, unknown> {
    this.sets.push({
      ...(args.update !== undefined ? { update: args.update } : {}),
      ...(args.destroy !== undefined ? { destroy: args.destroy } : {}),
    });
    for (const [id, patch] of Object.entries(args.update ?? {})) {
      const { mailboxIds } = patch as { mailboxIds?: Record<string, true> };
      const [target] = Object.keys(mailboxIds ?? {});
      if (target !== undefined) this.folderOf[id] = target;
    }
    // `destroy` is a move to Trash outside Trash (server arbitration W-A2).
    for (const id of args.destroy ?? []) this.folderOf[id] = FOLDERS.trash;
    return {
      accountId: ACCOUNT, oldState: "s", newState: "s2", destroyed: args.destroy ?? [],
      updated: Object.fromEntries(Object.keys(args.update ?? {}).map((id) => [id, null])),
    };
  }

  private respond(name: string, args: Record<string, unknown>): Record<string, unknown> {
    const base = { accountId: ACCOUNT, state: "s", notFound: [] };
    switch (name) {
      case "Mailbox/get":
        return { ...base, list: MAILBOXES };
      case "Email/query": {
        const { inMailbox } = (args.filter ?? {}) as { inMailbox?: string };
        const ids = Object.keys(this.subjects).filter(
          (id) => inMailbox === undefined || this.folderOf[id] === inMailbox,
        );
        this.lastIds = ids;
        return { accountId: ACCOUNT, queryState: "q", ids, position: 0, total: ids.length };
      }
      case "Email/set":
        return this.set(args);
      case "Email/get": {
        const ids = Array.isArray(args.ids) ? (args.ids as string[]) : this.lastIds;
        this.lastIds = ids;
        return { ...base, list: ids.map(this.email) };
      }
      case "Thread/get":
        return { ...base, list: this.lastIds.map((id) => ({ id: `t-${id}`, emailIds: [id] })) };
      default:
        return { ...base, list: [] };
    }
  }

  readonly fetch = (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
    const url = input instanceof Request ? input.url : String(input);
    const json = (body: unknown) => Promise.resolve(new Response(JSON.stringify(body)));
    if (url.includes("/.well-known/jmap")) {
      const mail = { "urn:ietf:params:jmap:mail": {} };
      return json({
        capabilities: { "urn:ietf:params:jmap:core": {}, ...mail },
        accounts: {
          [ACCOUNT]: { name: ME, isPersonal: true, isReadOnly: this.isReadOnly, accountCapabilities: mail },
        },
        primaryAccounts: { "urn:ietf:params:jmap:mail": ACCOUNT },
        username: ME,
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
        methodResponses: (body.methodCalls ?? []).map(
          ([name, args, id]) => [name, this.respond(name, args), id],
        ),
        sessionState: "s1",
      });
    }
    return json({});
  };
}

class StubEventSource {
  static readonly CLOSED = 2;
  readonly readyState = 0;
  addEventListener(): void { return undefined; }
  removeEventListener(): void { return undefined; }
  close(): void { return undefined; }
}

/** Call in `beforeEach`; undo with {@link resetMailShell}. */
export function prepareMailShell(server: FakeMailServer): void {
  localStorage.clear();
  window.sessionStorage.setItem("muu.session.v1", JSON.stringify({ username: ME, password: "secret" }));
  vi.stubGlobal("fetch", vi.fn(server.fetch));
  vi.stubGlobal("EventSource", StubEventSource);
  window.history.pushState(null, "", "/mail/inbox");
}

export function resetMailShell(): void {
  vi.unstubAllGlobals();
  window.sessionStorage.clear();
}

/** Renders the screen with the given media queries matching, once the list is up. */
export async function renderMailShell(media: readonly string[], waitForText: string): Promise<UserEvent> {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: media.includes(query),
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
  await screen.findAllByText(waitForText, undefined, { timeout: 5000 });
  return userEvent.setup();
}

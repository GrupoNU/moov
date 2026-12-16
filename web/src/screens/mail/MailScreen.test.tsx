import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { AuthProvider } from "../../auth/AuthProvider";
import { I18nProvider } from "../../i18n/I18nProvider";
// The shell renders in English under jsdom, so assertions read their expected
// names out of the table rather than hard-coding either language's literals.
import { en } from "../../i18n/strings";
import { PAGE_SIZE } from "../../mail/paging";
import { PrefsProvider } from "../../mail/PrefsProvider";
import { DEFAULT_PREFS } from "../../mail/prefs";
import { OfflineProvider } from "../../offline/OfflineProvider";
import { RouterProvider } from "../../router/RouterProvider";
import { MailScreen } from "./MailScreen";

/**
 * The shell's canary (E11).
 *
 * MailScreen is ~3,900 lines and, until this file, had ZERO component tests:
 * every one of its behaviours was covered only through the smaller components
 * it composes, or not at all. That is a gap no amount of unit coverage closes,
 * because the failures it admits are exactly the ones that only appear once
 * the pieces are wired together — a provider missing, a hook ordering change,
 * a client that never gets its session.
 *
 * # What this deliberately is and is not
 *
 * It is a CANARY, not a suite. It asserts that the shell mounts against a fake
 * server, renders the list, opens a message with Enter, and that the settings
 * gear walks its two-step path (E12: quick dock → full surface). Those cover
 * the shell's load-bearing seams: the JMAP plumbing, the keyboard layer's
 * connection to real state, and the settings surfaces.
 *
 * It is NOT an attempt to test the screen's behaviour exhaustively. The
 * behaviour lives in the components and hooks that already have their own
 * tests; duplicating them here through nine providers would be slow, brittle,
 * and would fail for reasons unrelated to what it claims to check.
 *
 * # Why the seam is `fetch`
 *
 * MailScreen builds its own `JmapClient` from stored credentials — deliberately
 * (P1: "which credential is this request using" must be answerable by
 * construction), which means there is no client prop to inject. The honest seam
 * is therefore the network itself: a fake server that answers the Session
 * request and the handful of JMAP methods the first paint makes.
 */

const ACCOUNT = "acct-1";

const SESSION = {
  capabilities: {
    "urn:ietf:params:jmap:core": { maxSizeUpload: 50_000_000 },
    "urn:ietf:params:jmap:mail": {},
  },
  accounts: {
    [ACCOUNT]: {
      name: "moov-test@example.test",
      isPersonal: true,
      isReadOnly: false,
      // Required by RFC 8620 §2 and always sent by our server. A first draft of
      // this fixture omitted it and the shell threw during render rather than
      // treating the feature as absent — the guard that now prevents that lives
      // in `mail/triage.ts`.
      accountCapabilities: { "urn:ietf:params:jmap:mail": {} },
    },
  },
  primaryAccounts: {
    "urn:ietf:params:jmap:mail": ACCOUNT,
    "urn:ietf:params:jmap:submission": ACCOUNT,
  },
  username: "moov-test@example.test",
  apiUrl: "http://localhost/jmap/api",
  downloadUrl: "http://localhost/jmap/download/{accountId}/{blobId}/{name}",
  uploadUrl: "http://localhost/jmap/upload/{accountId}",
  eventSourceUrl: "http://localhost/jmap/events",
  state: "s1",
};

const INBOX = {
  id: "mb-inbox",
  name: "Inbox",
  role: "inbox",
  parentId: null,
  sortOrder: 1,
  totalEmails: 2,
  unreadEmails: 1,
  totalThreads: 2,
  unreadThreads: 1,
  myRights: {},
  isSubscribed: true,
};

const EMAILS = [
  {
    id: "e1",
    threadId: "t1",
    mailboxIds: { "mb-inbox": true },
    keywords: {},
    subject: "The first message",
    preview: "Preview of the first",
    from: [{ name: "Ana", email: "ana@example.test" }],
    to: [{ name: null, email: "moov-test@example.test" }],
    receivedAt: "2026-08-30T10:00:00Z",
    size: 1024,
    hasAttachment: false,
  },
  {
    id: "e2",
    threadId: "t2",
    mailboxIds: { "mb-inbox": true },
    keywords: { $seen: true },
    subject: "The second message",
    preview: "Preview of the second",
    from: [{ name: "Beatriz", email: "bea@example.test" }],
    to: [{ name: null, email: "moov-test@example.test" }],
    receivedAt: "2026-08-30T09:00:00Z",
    size: 2048,
    hasAttachment: false,
  },
];

/**
 * What `Thread/get` claims thread `t1` contains.
 *
 * The default matches the window, which is the easy case. The star regression
 * overrides it with the shape the REAL server returns: `Thread/get` is
 * account-wide (RFC 8621 §3), so a thread whose other messages live in Archive
 * or Sent reports ids the inbox window never held.
 */
let threadOneEmailIds: readonly string[] = ["e1"];

/**
 * C-05: what `Thread/get` claims thread `t2` contains, and the member it can
 * grow. `e2-newer` is NEWER than the row's message and lives in Archive: the
 * inbox window never lists it, `Email/get` serves it, and it is the message
 * Gmail's rule opens — not the row's `e2`.
 */
let threadTwoEmailIds: readonly string[] = ["e2"];

const E2_NEWER = {
  id: "e2-newer",
  threadId: "t2",
  mailboxIds: { "mb-archive": true },
  keywords: { $seen: true },
  subject: "The second message",
  preview: "Preview of the newer reply",
  from: [{ name: "Beatriz", email: "bea@example.test" }],
  to: [{ name: null, email: "moov-test@example.test" }],
  receivedAt: "2026-08-30T11:00:00Z",
  size: 512,
  hasAttachment: false,
};

/** The ids the most recent `Email/get` served — what a `Thread/get` back-reference resolves to. */
let lastGetIds: readonly string[] = [];

/** Every `update` object the shell sent to `Email/set`, in order. */
let emailSetCalls: Record<string, unknown>[] = [];

/** Every `filter` the shell sent to `Email/query`, in order. */
let emailQueryFilters: unknown[] = [];

/**
 * Every `position` the shell asked `Email/query` for, in order (B-12).
 *
 * This is what makes the page-in-the-URL test assert the WIRING rather than
 * jsdom's history: the URL saying `?p=3` proves nothing on its own, but the
 * shell then asking the server for position 100 proves it read it.
 */
let emailQueryPositions: unknown[] = [];

/** Answers one JMAP method call with something shaped like the real thing. */
function respond(name: string, args: Record<string, unknown>): Record<string, unknown> {
  switch (name) {
    case "Mailbox/get":
      return { accountId: ACCOUNT, state: "mb-1", list: [INBOX], notFound: [] };
    case "Email/query":
      emailQueryFilters.push(args.filter);
      emailQueryPositions.push(args.position);
      return {
        accountId: ACCOUNT,
        queryState: "q-1",
        ids: EMAILS.map((email) => email.id),
        position: 0,
        total: EMAILS.length,
      };
    case "Email/get": {
      // Honour the requested ids so the reader's follow-up fetch resolves to
      // the message the list opened, not to the whole mailbox.
      const requested = args.ids;
      const ids = Array.isArray(requested) ? (requested as string[]) : undefined;
      const servable = [...EMAILS, E2_NEWER];
      const list =
        ids === undefined ? EMAILS : servable.filter((email) => ids.includes(email.id));
      lastGetIds = list.map((email) => email.id);
      return {
        accountId: ACCOUNT,
        state: "e-1",
        list: list.map((email) => ({
          ...email,
          bodyValues: { 1: { value: "The body.", isEncodingProblem: false, isTruncated: false } },
          textBody: [{ partId: "1", type: "text/plain" }],
          htmlBody: [],
        })),
        notFound: [],
      };
    }
    case "Thread/get": {
      const threads = [
        { id: "t1", emailIds: threadOneEmailIds },
        { id: "t2", emailIds: threadTwoEmailIds },
      ];
      /*
       * The reader asks with a back-reference to the `Email/get` before it
       * (`#ids` → `/list/*\/threadId`) and reads `list[0]`. A fake that
       * answered every thread regardless would hand the reader thread t1 for a
       * message in t2 — so the back-reference is honoured from the ids the
       * previous `Email/get` served.
       */
      const backRef = "#ids" in args;
      const wanted = backRef
        ? new Set(
            [...EMAILS, E2_NEWER]
              .filter((email) => lastGetIds.includes(email.id))
              .map((email) => email.threadId),
          )
        : undefined;
      return {
        accountId: ACCOUNT,
        state: "th-1",
        list: wanted === undefined ? threads : threads.filter((thread) => wanted.has(thread.id)),
        notFound: [],
      };
    }
    case "Email/set": {
      /*
       * The real server answers §5.3 per record: an id it cannot resolve comes
       * back in `notUpdated`, never as a thrown batch. Modelling that is the
       * whole point of the star regression below — a fake that blindly
       * succeeds would report green for the exact shape that fails in
       * production.
       */
      const update = (args.update ?? {}) as Record<string, unknown>;
      emailSetCalls.push(update);
      const updated: Record<string, null> = {};
      const notUpdated: Record<string, unknown> = {};
      for (const id of Object.keys(update)) {
        if (EMAILS.some((email) => email.id === id)) {
          updated[id] = null;
        } else {
          /*
           * What the real server does with a thread member this view never
           * fetched: `applyEmailUpdate` re-reads the row and answers §5.3
           * `notFound` when it cannot resolve the message's mailbox. One of
           * these is enough to make `dispatchAction` show the failure toast.
           */
          notUpdated[id] = {
            type: "notFound",
            description: "no Email with that id in this account",
          };
        }
      }
      return { accountId: ACCOUNT, oldState: "e-1", newState: "e-2", updated, notUpdated };
    }
    default:
      // Anything else the shell probes for (submission, vendor capabilities)
      // answers empty rather than erroring: an unimplemented extra must not
      // look like a broken server.
      return { accountId: ACCOUNT, state: "x", list: [], notFound: [] };
  }
}

function fakeFetch(input: RequestInfo | URL, init?: RequestInit): Promise<Response> {
  const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;

  if (url.includes("/.well-known/jmap")) {
    return Promise.resolve(
      new Response(JSON.stringify(SESSION), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
    );
  }

  if (url.includes("/jmap/api")) {
    const raw = typeof init?.body === "string" ? init.body : "{}";
    const body = JSON.parse(raw) as {
      methodCalls?: [string, Record<string, unknown>, string][];
    };
    const methodResponses = (body.methodCalls ?? []).map(
      ([name, args, id]) => [name, respond(name, args), id] as const,
    );
    return Promise.resolve(
      new Response(JSON.stringify({ methodResponses, sessionState: "s1" }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
    );
  }

  return Promise.resolve(new Response("{}", { status: 200 }));
}

/**
 * A no-op EventSource.
 *
 * The shell opens one for push. Left unstubbed, jsdom throws on construction
 * and the failure surfaces as an unrelated render error.
 */
class StubEventSource {
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSED = 2;
  readonly readyState = 0;
  onmessage: ((event: MessageEvent) => void) | null = null;
  onerror: ((event: Event) => void) | null = null;
  onopen: ((event: Event) => void) | null = null;
  // The shell only ever subscribes and closes; doing nothing is the whole
  // point, and each body says so rather than being empty.
  addEventListener(): void {
    return undefined;
  }
  removeEventListener(): void {
    return undefined;
  }
  close(): void {
    return undefined;
  }
}

function renderShell(): void {
  render(
    <I18nProvider>
      <AuthProvider>
        <RouterProvider>
          {/*
            `initialPrefs` is the provider's own documented test seam: it skips
            the prefs load, which is a JMAP round trip this canary is not about.
            The shell still gets a complete, valid set of preferences.
          */}
          <PrefsProvider
            client={undefined}
            session={undefined}
            accountId={ACCOUNT}
            initialPrefs={DEFAULT_PREFS}
          >
            <OfflineProvider accountId={ACCOUNT}>
              <MailScreen />
            </OfflineProvider>
          </PrefsProvider>
        </RouterProvider>
      </AuthProvider>
    </I18nProvider>,
  );
}

describe("MailScreen — the shell's canary", () => {
  beforeEach(() => {
    // The stored credential AuthProvider revalidates and MailScreen builds its
    // client from. Both read the same storage, which is what makes one write
    // here enough.
    window.sessionStorage.setItem(
      "moov.session.v1",
      JSON.stringify({ username: "moov-test@example.test", password: "secret" }),
    );
    vi.stubGlobal("fetch", vi.fn(fakeFetch));
    vi.stubGlobal("EventSource", StubEventSource);
    threadOneEmailIds = ["e1"];
    threadTwoEmailIds = ["e2"];
    emailSetCalls = [];
    emailQueryFilters = [];
    emailQueryPositions = [];
    /*
     * The router is backed by `window.location`, which jsdom keeps for the
     * whole FILE. Without this reset a test that navigated (the settings walk
     * ends on /settings/general) leaves the next shell mounting on that route,
     * where there is no message list at all.
     */
    window.history.replaceState(null, "", "/");
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    window.sessionStorage.clear();
  });

  it("mounts and renders the message list", async () => {
    renderShell();

    await waitFor(
      () => {
        expect(screen.getByText("The first message")).toBeInTheDocument();
      },
      { timeout: 5000 },
    );
    expect(screen.getByText("The second message")).toBeInTheDocument();
  });

  it("opens a message with Enter — the keyboard layer against real state", async () => {
    const user = userEvent.setup();
    renderShell();
    await waitFor(
      () => {
        expect(screen.getByText("The first message")).toBeInTheDocument();
      },
      { timeout: 5000 },
    );

    /*
     * Enter resolves through the SAME global handler the app installs, which
     * is the point: the resolver's own tests prove `Enter` means "open", and
     * this proves the shell is actually listening and has a selected row for
     * it to act on.
     */
    await user.keyboard("{Enter}");

    /*
     * The same 5 s allowance as the first paint above. Opening runs a second
     * fetch round trip (Email/get + Thread/get) and a reader render through
     * the full provider stack; with the 1 s default this failed on a loaded
     * machine running the suite in parallel while passing alone — a timeout
     * measuring the host, not the keyboard layer.
     */
    await waitFor(
      () => {
        // The reader shows the body; the list only ever showed the preview.
        expect(screen.getByText("The body.")).toBeInTheDocument();
      },
      { timeout: 5000 },
    );
  });

  /**
   * E12: the gear is a TWO-STEP affordance now (canon 07 §1, §4).
   *
   * The gear opens the quick-settings dock; the dock's "See all settings" is
   * what opens the full surface. This walks both steps against the real shell,
   * because the wiring between them is the thing a unit test of either piece
   * alone cannot see — the panel does not know what a settings dialog is, and
   * the dialog does not know a panel exists.
   */
  it("opens quick settings from the gear, and the full surface from there", async () => {
    const user = userEvent.setup();
    renderShell();
    await waitFor(
      () => {
        expect(screen.getByText("The first message")).toBeInTheDocument();
      },
      { timeout: 5000 },
    );

    await user.click(screen.getByRole("button", { name: "Settings" }));

    const panel = await screen.findByRole("complementary", {
      name: "Quick settings",
    });
    /*
     * The dock is NOT a modal: the mail behind it must still be on screen,
     * which is the whole reason it is a docked panel rather than a dialog.
     *
     * `getAllBy`, because by this point in the file a message may be open and
     * the subject then appears in BOTH the list row and the reader's heading.
     * Asserting on exactly one would be asserting on the reading pane's state,
     * which is not what this test is about.
     */
    expect(screen.getAllByText("The first message").length).toBeGreaterThan(0);

    await user.click(
      within(panel).getByRole("button", { name: "See all settings" }),
    );

    await waitFor(() => {
      expect(screen.getByRole("heading", { name: "Settings" })).toBeInTheDocument();
    });
    // The panel hands OFF rather than stacking: leaving a shrunken list behind
    // the sheet is a layout the user never asked for.
    expect(
      screen.queryByRole("complementary", { name: "Quick settings" }),
    ).not.toBeInTheDocument();
  });

  /**
   * "Destacados" end to end (pilot finding 3).
   *
   * The rail entry, the route, and — the part that would fail silently — the
   * FILTER that reaches the wire. A bare `{hasKeyword:"$flagged"}` is refused
   * by the real server ("this filter needs an inMailbox or a text condition to
   * be answerable"), and a refusal renders as an empty list, so a drift here
   * would look exactly like "you have no starred mail".
   */
  it("routes to Destacados from the rail and asks the server the shape it accepts", async () => {
    const user = userEvent.setup();
    renderShell();
    await waitFor(
      () => {
        expect(screen.getAllByText("The first message").length).toBeGreaterThan(0);
      },
      { timeout: 5000 },
    );

    const entries = screen.getAllByRole("button", { name: /starred/i });
    const entry = entries[entries.length - 1];
    if (entry === undefined) throw new Error("no Destacados entry in the rail");
    await user.click(entry);

    await waitFor(() => {
      expect(window.location.pathname).toBe("/starred");
    });

    const starredQuery = emailQueryFilters.find(
      (filter) => JSON.stringify(filter).includes("$flagged"),
    );
    expect(starredQuery).toEqual({
      operator: "AND",
      conditions: [{ inMailbox: "mb-inbox" }, { hasKeyword: "$flagged" }],
    });
  }, 20000);

  /**
   * The star regression (pilot finding 4: "clicking the star errors").
   *
   * # The root cause, and why every test before this one missed it
   *
   * `idsOfGroup` answers "what is this conversation, really" from the
   * `Thread/get` that rides the list's batch. `Thread/get` is ACCOUNT-WIDE
   * (RFC 8621 §3): its `emailIds` name every message of the thread, including
   * the ones sitting in Archive, Sent or Trash that the inbox window never
   * fetched. The star handed that whole set to `Email/set`.
   *
   * Client-side, `planAction` silently SKIPS the ids it cannot find in the
   * window — so the optimistic paint covered one message while the request
   * carried five. Server-side, the ids are real, but nothing guarantees the
   * shell can resolve them, and any the server declines come back in
   * `notUpdated`. `dispatchAction` then reads `result.failed.length > 0` and
   * shows "Esa acción no se aplicó" — the error the pilot user saw — on a star that
   * had, in fact, partially worked.
   *
   * The fix scopes the row action to the messages the LIST actually holds:
   * `idsOfGroup` intersects the thread's membership with the current window.
   * That is also the semantically right answer for a folder view — starring a
   * conversation in the inbox stars the inbox's copy, not a reply filed away
   * in Archive months ago.
   *
   * Every earlier test missed it because the fixture's `Thread/get` returned
   * exactly the windowed id. This one returns the real shape.
   */
  it("stars a conversation without erroring when its thread reaches outside the window", async () => {
    // `t1` really has three messages; the inbox window holds only `e1`.
    threadOneEmailIds = ["e1", "e-archived", "e-sent"];
    const user = userEvent.setup();
    renderShell();
    await waitFor(
      () => {
        expect(screen.getByText("The first message")).toBeInTheDocument();
      },
      { timeout: 5000 },
    );

    /*
     * The LAST matching row. This file renders the shell once per test into a
     * shared document (there is no global `cleanup()`), so earlier renders are
     * still mounted and `getAllByRole("row")` sees their rows too. Taking the
     * most recent one keeps this test about the shell it just rendered.
     */
    const rows = screen
      .getAllByRole("row")
      .filter((candidate) => within(candidate).queryByText("The first message") !== null);
    const row = rows[rows.length - 1];
    if (row === undefined) throw new Error("no row for the first message");
    await user.click(within(row).getByRole("button", { name: "Star" }));

    await waitFor(() => {
      expect(emailSetCalls.length).toBeGreaterThan(0);
    }, { timeout: 4000 });

    /*
     * The request carries ONLY what the window holds. Sending `e-archived`
     * would be asking the server to change a message this view never showed —
     * and would come back `notUpdated`, which is what produced the error.
     */
    const update = emailSetCalls[0] ?? {};
    expect(Object.keys(update)).toEqual(["e1"]);
    expect(update.e1).toEqual({ "keywords/$flagged": true });

    // And the user sees the success sentence, never the failure one.
    expect(screen.queryByText(/did not go through/i)).not.toBeInTheDocument();
    /*
     * A longer budget than the file's default: this is the fourth shell in one
     * jsdom document (no global cleanup), and userEvent's pointer sequence
     * walks all of them. The assertions above are what the test is about; the
     * clock is only the cost of running last.
     */
  }, 20000);
  /**
   * C-05: WHICH message a route's id means, wired through the real shell.
   *
   * ConversationView's own tests prove the two seeds; what only the shell can
   * prove is the classification — that a row click yields NO target while a
   * URL typed or reloaded yields one — because the URL is identical in both
   * cases and the difference lives in `openFromRow`.
   */
  const expandedMessageIds = (): string[] =>
    screen
      .getAllByRole("button", { expanded: true })
      .map((button) => button.closest("[data-message-id]")?.getAttribute("data-message-id"))
      .filter((id): id is string => id !== undefined && id !== null);

  it("opened from a thread row, the conversation shows Gmail's set — not the row's representative", async () => {
    const user = userEvent.setup();
    threadTwoEmailIds = ["e2", "e2-newer"];
    renderShell();
    await waitFor(
      () => {
        expect(screen.getByText("The second message")).toBeInTheDocument();
      },
      { timeout: 5000 },
    );

    await user.click(screen.getByText("The second message"));

    // Both members render; only the NEWER one is open. The row's own e2 —
    // read, older — stays collapsed, which is the "2 of 3 open" defect fixed.
    await waitFor(() => {
      expect(screen.getAllByText("Beatriz").length).toBeGreaterThanOrEqual(2);
    });
    await waitFor(() => {
      expect(expandedMessageIds()).toEqual(["e2-newer"]);
    });
  });

  it("opened by its URL, the named message is expanded as well as the newest", async () => {
    threadTwoEmailIds = ["e2", "e2-newer"];
    // A permalink: the same URL a row click would produce, arrived at without
    // a row click — a bookmark, a reload, a link from elsewhere.
    window.history.replaceState(null, "", "/mail/inbox/e2");
    renderShell();

    await waitFor(
      () => {
        expect(screen.getAllByText("Beatriz").length).toBeGreaterThanOrEqual(2);
      },
      { timeout: 5000 },
    );
    await waitFor(() => {
      expect(expandedMessageIds()).toEqual(["e2", "e2-newer"]);
    });
  });

  /**
   * B-06: the bulk verbs appear WITH a selection and not before.
   *
   * The shell is the only place this is decidable. `ActionBar` renders its
   * verbs whenever it is mounted — that is its job — so the question "is a
   * strip of eleven dead buttons sitting over an inbox nobody has selected
   * anything in" is a question about who mounts it, which is here.
   */
  it("shows no bulk verbs until something is selected, then shows them (B-06)", async () => {
    const user = userEvent.setup();
    renderShell();
    await waitFor(
      () => {
        expect(screen.getByText("The first message")).toBeInTheDocument();
      },
      { timeout: 5000 },
    );

    /*
     * The bar is probed by its ROLE, not by one of its buttons.
     *
     * Two probes were tried first and both were wrong, which is worth recording
     * because both look obviously right. "Archive": the row's four hover
     * actions include an archive button and they are deliberately in the DOM at
     * all times (`MessageList` renders them and CSS reveals them, rather than
     * re-mounting three buttons on every pointer move across a virtualized
     * list), so a name query finds one per rendered row. "Move to": the reading
     * pane has its own `MoveMenu`, so the name is not unique to this bar
     * either.
     *
     * `role="toolbar"` is what the ActionBar actually IS, and asking for the
     * thing itself is both unambiguous and the assertion that will still mean
     * what it says after the verbs are next reshuffled.
     */
    const bulkBar = (): HTMLElement | null => screen.queryByRole("toolbar");
    expect(bulkBar()).toBeNull();

    // The chrome strip, by contrast, is there the whole time — this is a swap,
    // not a toolbar that comes and goes.
    const refresh = (): HTMLElement =>
      screen.getByRole("button", { name: en["list.refresh"] });
    expect(refresh()).toBeInTheDocument();

    // Select one row through its own checkbox: the user's gesture, not a
    // reducer call, so this also proves the selection reaches the shell.
    const boxes = screen.getAllByRole("checkbox", {
      name: en["action.selectRow"],
    });
    await user.click(boxes[0]!);

    await waitFor(() => {
      expect(bulkBar()).not.toBeNull();
    });
    // And the chrome is still mounted underneath, which is what makes the
    // overlay a swap rather than a replacement.
    expect(refresh()).toBeInTheDocument();
  });

  /**
   * B-05: the view's `⋮` opens with NOTHING selected.
   *
   * That is the whole point of it and the reason it is on the chrome strip
   * rather than in the ActionBar next door: its items act on the LIST. The
   * review's correction to its own driver was that the menu was never broken —
   * `ListToolbar` implements it with `disabled={false}` — it simply had no
   * `renderOverflow` passed, so the trigger did not render at all. This is the
   * assertion that would have caught that.
   */
  it("opens the view's overflow menu with an empty selection (B-05)", async () => {
    const user = userEvent.setup();
    renderShell();
    await waitFor(
      () => {
        expect(screen.getByText("The first message")).toBeInTheDocument();
      },
      { timeout: 5000 },
    );

    // No selection: the bulk bar is absent (B-06) and this menu is still here.
    expect(screen.queryByRole("toolbar")).toBeNull();

    /*
     * The EXACT labels from the string table, not hand-written regexes.
     *
     * Two things this test learned by failing. The shell renders in ENGLISH
     * under jsdom, so Spanish literals matched nothing — and the failure read
     * as "the menu never opened" rather than "the assertion is in the wrong
     * language". And a loose `/more/i` matches other chrome besides this
     * trigger, so the click landed elsewhere. Reading the names out of `en`
     * makes the test wrong in exactly one place if a string is ever renamed,
     * instead of silently passing against a stale copy of it.
     */
    const more = screen.getByRole("button", { name: en["action.more"] });
    expect(more).not.toBeDisabled();
    await user.click(more);

    // Gmail's three view-level items, all of which act on the list.
    expect(
      await screen.findByRole("menuitem", { name: en["list.overflow.markPageRead"] }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("menuitem", { name: en["list.overflow.selectMatching"] }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("menuitem", { name: en["list.overflow.refresh"] }),
    ).toBeInTheDocument();

    /*
     * And "select everything that matches" reaches the SAME reducer the
     * checkbox and the `* a` chord do — proven by the bulk bar appearing,
     * which only happens when the shell's selection state actually changed.
     */
    await user.click(
      screen.getByRole("menuitem", { name: en["list.overflow.selectMatching"] }),
    );
    await waitFor(() => {
      expect(screen.queryByRole("toolbar")).not.toBeNull();
    });
  });

  /**
   * B-12: the page is in the URL, so Back steps through pages.
   *
   * The pager's own arithmetic is `mail/paging.ts` and the URL shape is
   * `router/routes.ts`; both are pure and tested there. What is only decidable
   * HERE is the wiring the review found missing: that paging pushes a history
   * entry rather than assigning to local state, so Back returns to the previous
   * page instead of leaving the app.
   */
  it("puts the page in the URL and steps back through pages (B-12)", async () => {
    // No `userEvent` here: the fixture's short page correctly disables the
    // pager's arrow, so the navigation is driven through the URL — which is the
    // path a bookmark, a reload and Back all take anyway.
    renderShell();
    await waitFor(
      () => {
        expect(screen.getByText("The first message")).toBeInTheDocument();
      },
      { timeout: 5000 },
    );

    /*
     * Page one carries no URL parameter — one destination, one URL — and sends
     * no `position` either: `mail/api.ts` omits it at 0, which is RFC 8620's
     * own default. So "page one" is `undefined` on the wire, not `0`.
     */
    expect(window.location.search).toBe("");
    expect(emailQueryPositions).toContain(undefined);
    expect(emailQueryPositions).not.toContain(2 * PAGE_SIZE);

    /*
     * The OLDER arrow is correctly disabled here: the fixture serves a short
     * page, the result is exhausted, and `hasNextPage` refuses an arrow that
     * would page into nothing. So the navigation is driven through the URL
     * instead — which is not a workaround but the more valuable path, because
     * it is the one a bookmark, a reload and Back all take, and it is exactly
     * the one that did not work before B-12: `?p=` was not in the route model
     * at all, so the list always rendered page one whatever the URL said.
     */
    expect(screen.getByRole("button", { name: en["list.page.older"] })).toBeDisabled();

    // In `act`, because the popstate listener sets router state synchronously
    // and React otherwise warns that an update escaped the test's control.
    act(() => {
      window.history.pushState(null, "", "/mail/inbox?p=3");
      window.dispatchEvent(new PopStateEvent("popstate"));
    });

    /*
     * The assertion that matters. Not that the URL says `?p=3` — jsdom would
     * report that whether or not the app noticed — but that the shell READ it
     * and asked the server for the third page: position 100, from page 3 over
     * `PAGE_SIZE` 50.
     */
    await waitFor(() => {
      expect(emailQueryPositions).toContain(2 * PAGE_SIZE);
    });

    // And Back returns to the page before it rather than out of the app, with
    // the shell re-querying position 0 rather than leaving page 3 on screen.
    emailQueryPositions = [];
    window.history.back();
    await waitFor(() => {
      expect(window.location.search).toBe("");
    });
    await waitFor(() => {
      expect(emailQueryPositions).toContain(undefined);
    });
  });

/**
 * E-14 — the context strip over a results list.
 *
 * A results list looked exactly like a folder: same rows, same toolbar, no
 * title. The only thing distinguishing them was the text still sitting in the
 * box at the top of the screen, which is not where the eye is once it has moved
 * down to the results — and the only way back to the inbox was to find that box
 * again.
 */
describe("E-14 — a results list says what it is", () => {
  /*
   * Found by its own class, not by its text.
   *
   * The E-08 row in the search DROPDOWN also says "All results for …" — it is
   * the same sentence answering a different question — so a text query matches
   * both. The strip is the one over the LIST, and its class is what says so.
   */
  const strip = (): HTMLElement | null =>
    document.querySelector<HTMLElement>('[class*="searchContextText"]');

  it("names the query and the scope over the results", async () => {
    window.history.replaceState(null, "", "/search?q=arquitectura");
    renderShell();

    await waitFor(
      () => {
        expect(strip()).not.toBeNull();
      },
      { timeout: 5000 },
    );

    expect(strip()?.textContent).toContain("arquitectura");
    // E-15 changed what the default scope MEANS, so the strip states it: "all
    // mail" is the answer to a question the user never asked out loud, and
    // saying it is what keeps a result from being read as folder-scoped.
    expect(strip()?.textContent).toContain(en["search.options.scopeDefault"]);
  });

  it("offers a way out that does not require finding the search box again", async () => {
    const user = userEvent.setup();
    window.history.replaceState(null, "", "/search?q=arquitectura");
    renderShell();

    await waitFor(
      () => {
        expect(strip()).not.toBeNull();
      },
      { timeout: 5000 },
    );

    const clear = document.querySelector<HTMLElement>('[class*="searchContextClear"]');
    expect(clear).not.toBeNull();
    await user.click(clear!);

    await waitFor(() => {
      expect(strip()).toBeNull();
    });
  });
});
});

/**
 * A-11 — an empty view keeps its chrome.
 *
 * "Pospuestos" before the first snooze had no folder behind it, and the
 * placeholder that said so REPLACED the whole column: the review saw a blue
 * band alone on a white page and read the view as broken rather than empty.
 * That reading is the finding — a surface with no controls on it looks like a
 * surface that failed to render.
 *
 * Gmail keeps the chrome on an empty view. The select-all box, the refresh
 * button and the pager stay exactly where they are and only the ROWS are
 * missing, which is what makes "there is nothing here" distinguishable from
 * "something went wrong".
 */
describe("A-11 — Pospuestos vacío keeps the toolbar", () => {
  beforeEach(() => {
    window.sessionStorage.setItem(
      "moov.session.v1",
      JSON.stringify({ username: "moov-test@example.test", password: "secret" }),
    );
    vi.stubGlobal("fetch", vi.fn(fakeFetch));
    vi.stubGlobal("EventSource", StubEventSource);
    window.history.replaceState(null, "", "/snoozed");
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    window.sessionStorage.clear();
    window.history.replaceState(null, "", "/");
  });

  it("draws the list toolbar over the placeholder, not instead of it", async () => {
    renderShell();

    // The placeholder itself — the honest statement that GC-10 has not created
    // the folder yet, and the reason nothing is fetched for this route.
    await waitFor(
      () => {
        expect(screen.getByText(en["snooze.emptyPlaceholder"])).toBeInTheDocument();
      },
      { timeout: 5000 },
    );

    // And the chrome ABOVE it. Refresh is the toolbar's most stable landmark:
    // it is present in every mode, online and offline, with or without a
    // pager, so its absence means the row is genuinely gone rather than merely
    // rendered in a different shape.
    expect(screen.getByRole("button", { name: en["list.refresh"] })).toBeInTheDocument();
  });

  it("puts the view's query in the search box, with a way out", async () => {
    const user = userEvent.setup();
    renderShell();

    await waitFor(
      () => {
        expect(screen.getByText("in:snoozed")).toBeInTheDocument();
      },
      { timeout: 5000 },
    );

    /*
     * Both ways into Pospuestos — this placeholder route and the real folder
     * once GC-10 creates it — carry the SAME label, because they are one view
     * to the user.
     *
     * The label is derived from the route and never stored, which is what
     * makes leaving it safe with no clearing logic at all: the ✕ navigates to
     * the inbox and the next render simply produces `undefined`. There is no
     * state here for a missed update to strand.
     */
    await user.click(screen.getByRole("button", { name: en["search.clearView"] }));
    await waitFor(() => {
      expect(screen.queryByText("in:snoozed")).toBeNull();
    });
  });
});

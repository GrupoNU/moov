import { describe, expect, it, vi } from "vitest";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { JmapClient } from "@muu/core/api/jmap";
import { I18nProvider } from "../../i18n/I18nProvider";
import { KEYWORD_SEEN, type Email, type Thread } from "@muu/core/mail/types";
import {
  ConversationView,
  type ConversationControls,
  type ReplyTarget,
} from "./ConversationView";

/**
 * The conversation reader in a real DOM (L3 epic E1, canon §2.1).
 *
 * The state machine's rules are enumerated in `mail/conversation.test.ts`;
 * what is proved HERE is what a pure module cannot be: that the thread is
 * actually fetched in two stages, that a collapsed message costs no body
 * request, that expanding one fetches exactly its own, and that read-marking
 * reaches the caller with only the expanded ids.
 *
 * The JMAP client is stubbed at `call`, which is the seam every fetch in this
 * component goes through — stubbing the api module's functions instead would
 * verify that the component calls a mock rather than that it makes the right
 * requests.
 */

const ACCOUNT = "a";

function email(id: string, receivedAt: string, overrides: Partial<Email> = {}): Email {
  return {
    id,
    threadId: "t1",
    mailboxIds: { inbox: true },
    keywords: { [KEYWORD_SEEN]: true },
    from: [{ name: `Sender ${id}`, email: `${id}@example.com` }],
    subject: "A subject",
    preview: `preview of ${id}`,
    receivedAt,
    ...overrides,
  };
}

/** A message with a body, as `Email/get` with bodyValues returns it. */
function withBody(base: Email, text: string): Email {
  return {
    ...base,
    textBody: [
      {
        partId: "1",
        blobId: null,
        size: text.length,
        name: null,
        type: "text/plain",
        charset: "utf-8",
        disposition: null,
        cid: null,
        language: null,
        location: null,
      },
    ],
    bodyValues: { "1": { value: text, isEncodingProblem: false, isTruncated: false } },
  };
}

const M1 = email("m1", "2026-08-01T10:00:00Z");
const M2 = email("m2", "2026-08-02T10:00:00Z");
const M3 = email("m3", "2026-08-03T10:00:00Z");
const THREAD: Thread = { id: "t1", emailIds: ["m1", "m2", "m3"] };

/**
 * A JMAP client whose `call` answers from a canned thread, recording every
 * request so a test can assert on what was ASKED, not only on what rendered.
 */
function stubClient(rows: readonly Email[], bodies: Record<string, Email>) {
  const calls: { method: string; args: Record<string, unknown> }[] = [];
  const client = new JmapClient({ username: "u", password: "p" });
  vi.spyOn(client, "call").mockImplementation((invocations) => {
    const [name, args, id] = invocations[0] as [string, Record<string, unknown>, string];
    calls.push({ method: name, args });
    const ids = (args.ids ?? []) as readonly string[];
    // The two stages differ by whether body values were requested — exactly
    // the distinction the component's two fetch functions encode.
    const wantsBodies = args.fetchTextBodyValues === true;
    const list = wantsBodies
      ? ids.map((wanted) => bodies[wanted]).filter((m): m is Email => m !== undefined)
      : rows.filter((row) => ids.includes(row.id));
    return Promise.resolve({ methodResponses: [[name, { list }, id]] } as never);
  });
  return { client, calls };
}

function renderConversation(
  overrides: {
    readonly openEmail?: Email;
    readonly targetMessageId?: string;
    readonly thread?: Thread;
    readonly rows?: readonly Email[];
    readonly bodies?: Record<string, Email>;
    readonly onMarkRead?: (ids: readonly string[]) => void;
    readonly onControls?: (c: ConversationControls | undefined) => void;
    readonly inlineCompose?: React.ReactNode;
    readonly onReplyTarget?: (t: ReplyTarget | undefined) => void;
  } = {},
) {
  const openEmail = overrides.openEmail ?? withBody(M3, "the newest message");
  const rows = overrides.rows ?? [M1, M2, M3];
  const bodies = overrides.bodies ?? {
    m1: withBody(M1, "the oldest message"),
    m2: withBody(M2, "the middle message"),
    m3: withBody(M3, "the newest message"),
  };
  const { client, calls } = stubClient(rows, bodies);

  const props = {
    openEmail,
    ...(overrides.targetMessageId !== undefined
      ? { targetMessageId: overrides.targetMessageId }
      : {}),
    thread: overrides.thread ?? THREAD,
    client,
    accountId: ACCOUNT,
    signImageUrls: vi.fn().mockResolvedValue(new Map()),
    allowRemoteImages: true,
    autoLoadImages: false,
    onReply: vi.fn(),
    onForward: vi.fn(),
    onMarkRead: overrides.onMarkRead ?? vi.fn(),
    ...(overrides.onControls !== undefined ? { onControls: overrides.onControls } : {}),
    ...(overrides.inlineCompose !== undefined
      ? { inlineCompose: overrides.inlineCompose }
      : {}),
    ...(overrides.onReplyTarget !== undefined
      ? { onReplyTarget: overrides.onReplyTarget }
      : {}),
  };

  render(
    <I18nProvider locale="es">
      <ConversationView {...props} />
    </I18nProvider>,
  );
  return { calls, props };
}

/** The ids whose FULL bodies were requested, across every recorded call. */
function bodyRequests(calls: { method: string; args: Record<string, unknown> }[]): string[] {
  return calls
    .filter((call) => call.args.fetchTextBodyValues === true)
    .flatMap((call) => (call.args.ids ?? []) as readonly string[]);
}

/**
 * The MESSAGE toggles that are open.
 *
 * Scoped to the message rows deliberately: the conversation bar's own
 * expand-all control also carries `aria-expanded`, so a bare role query counts
 * it too and every "how many are open" assertion is off by one. Scoping by the
 * article each toggle lives in is what makes the count mean what it says.
 */
function expandedMessages(): HTMLElement[] {
  return screen
    .getAllByRole("button", { expanded: true })
    .filter((button) => button.closest("[data-message-id]") !== null);
}

function collapsedMessages(): HTMLElement[] {
  return screen
    .getAllByRole("button", { expanded: false })
    .filter((button) => button.closest("[data-message-id]") !== null);
}

describe("the conversation reader", () => {
  it("renders every message of the thread, oldest first", async () => {
    renderConversation();
    // Canon §2.1: "the latest email at the bottom of a conversation thread".
    await waitFor(() => {
      expect(screen.getByText("Sender m1")).toBeInTheDocument();
    });
    const senders = screen.getAllByText(/^Sender m/).map((node) => node.textContent);
    expect(senders).toEqual(["Sender m1", "Sender m2", "Sender m3"]);
  });

  it("collapses everything except the newest", async () => {
    renderConversation();
    await waitFor(() => {
      expect(screen.getByText("Sender m1")).toBeInTheDocument();
    });
    // Each message's toggle carries its expanded state; only the newest is open.
    const toggles = collapsedMessages();
    expect(toggles.length).toBeGreaterThanOrEqual(2);
    expect(expandedMessages()).toHaveLength(1);
  });

  /*
   * C-05: the two ways a conversation opens, and what each expands.
   *
   * From a thread ROW the route carries the row's representative — in Sent,
   * the user's own reply in the middle of the thread. That id is how the body
   * was fetched, not a request to expand it: Gmail's set (newest + unread)
   * alone decides. From a PERMALINK or a search hit the id IS the request,
   * and the named message opens whatever its age.
   */
  it("opened from a thread row, expands only the newest — not the row's representative", async () => {
    // The route named m2 (read, in the middle); no target was given.
    renderConversation({ openEmail: withBody(M2, "the middle message") });
    await waitFor(() => {
      expect(screen.getByText("Sender m1")).toBeInTheDocument();
    });
    await waitFor(() => {
      expect(expandedMessages()).toHaveLength(1);
    });
    const open = expandedMessages()[0]?.closest("[data-message-id]");
    expect(open).toHaveAttribute("data-message-id", "m3");
  });

  it("opened by permalink or search hit, expands the named message as well as the newest", async () => {
    renderConversation({
      openEmail: withBody(M2, "the middle message"),
      targetMessageId: "m2",
    });
    await waitFor(() => {
      expect(expandedMessages()).toHaveLength(2);
    });
    const openIds = expandedMessages().map((button) =>
      button.closest("[data-message-id]")?.getAttribute("data-message-id"),
    );
    expect(openIds).toEqual(["m2", "m3"]);
  });

  it("expands an unread message wherever it sits in the thread", async () => {
    const unreadMiddle = email("m2", "2026-08-02T10:00:00Z", { keywords: {} });
    renderConversation({ rows: [M1, unreadMiddle, M3] });
    await waitFor(() => {
      // Two expanded: the newest, and the unread one in the middle.
      expect(expandedMessages()).toHaveLength(2);
    });
  });

  it("does NOT fetch bodies for collapsed messages", async () => {
    // THE performance rule: the pilot's largest real thread has 24 messages.
    const { calls } = renderConversation();
    await waitFor(() => {
      expect(screen.getByText("Sender m1")).toBeInTheDocument();
    });
    // m3 arrives with its body already (the reader's own Email/get), so a
    // correct implementation requests NOTHING here.
    expect(bodyRequests(calls)).toEqual([]);
  });

  it("fetches exactly one body when one message is expanded", async () => {
    const user = userEvent.setup();
    const { calls } = renderConversation();
    await waitFor(() => {
      expect(screen.getByText("Sender m1")).toBeInTheDocument();
    });

    await user.click(screen.getByText("Sender m1"));

    await waitFor(() => {
      expect(bodyRequests(calls)).toEqual(["m1"]);
    });
    // And not the other collapsed one.
    expect(bodyRequests(calls)).not.toContain("m2");
  });

  it("asks the server for the thread's rows without body values", async () => {
    const { calls } = renderConversation();
    await waitFor(() => {
      expect(screen.getByText("Sender m1")).toBeInTheDocument();
    });
    const rowCall = calls.find((call) => call.args.fetchTextBodyValues !== true);
    expect(rowCall?.method).toBe("Email/get");
    expect(rowCall?.args.ids).toEqual(["m1", "m2", "m3"]);
  });
});

describe("read-marking", () => {
  it("marks only the messages that expanded, never the whole thread", async () => {
    const onMarkRead = vi.fn();
    const unreadThread = [
      email("m1", "2026-08-01T10:00:00Z", { keywords: {} }),
      email("m2", "2026-08-02T10:00:00Z", { keywords: {} }),
      email("m3", "2026-08-03T10:00:00Z", { keywords: {} }),
    ];
    renderConversation({
      openEmail: withBody(unreadThread[2]!, "newest"),
      rows: unreadThread,
      onMarkRead,
    });

    await waitFor(() => {
      expect(onMarkRead).toHaveBeenCalled();
    });
    /*
     * Every message here is unread, so `initialExpanded` opens all three and
     * all three are marked — which is correct AND is exactly why the next
     * test matters: with a read thread, only the newest is touched.
     */
    const marked = onMarkRead.mock.calls.flatMap((call) => call[0] as readonly string[]);
    expect(new Set(marked)).toEqual(new Set(["m1", "m2", "m3"]));
  });

  it("marks nothing when the whole thread is already read", async () => {
    const onMarkRead = vi.fn();
    renderConversation({ onMarkRead });
    await waitFor(() => {
      expect(screen.getByText("Sender m1")).toBeInTheDocument();
    });
    expect(onMarkRead).not.toHaveBeenCalled();
  });

  it("issues no write when an ALREADY-READ message is expanded", async () => {
    const user = userEvent.setup();
    const onMarkRead = vi.fn();
    // The complement of the rule above: read-marking is driven by expansion,
    // but it must still be a no-op for a message that is already read, or
    // every click in a thread would cost a pointless round trip.
    renderConversation({ onMarkRead });
    await waitFor(() => {
      expect(screen.getByText("Sender m1")).toBeInTheDocument();
    });
    await user.click(screen.getByText("Sender m1"));
    await waitFor(() => {
      expect(expandedMessages().length).toBeGreaterThan(1);
    });
    // Already read: expanding must not issue a pointless write.
    expect(onMarkRead).not.toHaveBeenCalled();
  });
});

describe("the expand/collapse-all control (C-06)", () => {
  /*
   * C-06: the text strip ("Conversación con N mensajes / Expandir todo") is
   * gone. The control is Gmail's double chevron in the PANE's header, drawn
   * from `allExpanded`/`messageCount` published with the controls — so what
   * is pinned here is that the strip is absent and the published facts track
   * the state the pane will render from.
   */
  it("renders no text strip of its own any more", async () => {
    renderConversation();
    await waitFor(() => {
      expect(screen.getByText("Sender m1")).toBeInTheDocument();
    });
    expect(screen.queryByRole("button", { name: /expandir todo/i })).not.toBeInTheDocument();
    expect(screen.queryByText(/conversación con/i)).not.toBeInTheDocument();
  });

  it("publishes allExpanded and the count, and keeps them current", async () => {
    let controls: ConversationControls | undefined;
    renderConversation({
      onControls: (next) => {
        if (next !== undefined) controls = next;
      },
    });
    await waitFor(() => {
      expect(controls?.messageCount).toBe(3);
    });
    expect(controls?.allExpanded).toBe(false);

    await act(async () => {
      controls?.expandAll();
      await Promise.resolve();
    });
    await waitFor(() => {
      expect(expandedMessages()).toHaveLength(3);
    });
    // The published fact flipped WITH the state — a stale `false` here would
    // draw the header's chevron pointing the wrong way.
    await waitFor(() => {
      expect(controls?.allExpanded).toBe(true);
    });

    await act(async () => {
      controls?.collapseAll();
      await Promise.resolve();
    });
    await waitFor(() => {
      expect(expandedMessages()).toHaveLength(1);
    });
    await waitFor(() => {
      expect(controls?.allExpanded).toBe(false);
    });
  });
});

describe("the keyboard controls it publishes", () => {
  it("hands the caller expandAll, collapseAll and goToMessage", async () => {
    let controls: ConversationControls | undefined;
    renderConversation({
      onControls: (next) => {
        if (next !== undefined) controls = next;
      },
    });
    await waitFor(() => {
      expect(controls).toBeDefined();
    });
    expect(typeof controls?.expandAll).toBe("function");
    expect(typeof controls?.collapseAll).toBe("function");
    expect(typeof controls?.goToMessage).toBe("function");
  });

  it("walks the thread with repeated `p`, expanding as it goes", async () => {
    /*
     * The staleness trap this exists for: `goToMessage` closes over the
     * current message, so a callback that was published once and never
     * refreshed would move ONE step and then keep re-deciding from the same
     * starting point. Pressing twice is what catches that; pressing once
     * cannot.
     */
    let controls: ConversationControls | undefined;
    renderConversation({
      onControls: (next) => {
        if (next !== undefined) controls = next;
      },
    });
    await waitFor(() => {
      expect(screen.getByText("Sender m1")).toBeInTheDocument();
    });

    // Start on m3 (the open one) and walk backwards: m2, then m1.
    await act(async () => {
      controls?.goToMessage("previous");
      await Promise.resolve();
    });
    await waitFor(() => {
      expect(expandedMessages()).toHaveLength(2);
    });

    await act(async () => {
      controls?.goToMessage("previous");
      await Promise.resolve();
    });
    await waitFor(() => {
      // Three: the second press moved on from m2 rather than re-deciding
      // from m3 and re-expanding it.
      expect(expandedMessages()).toHaveLength(3);
    });
  });

  it("stops at the end of the thread rather than wrapping", async () => {
    let controls: ConversationControls | undefined;
    renderConversation({
      onControls: (next) => {
        if (next !== undefined) controls = next;
      },
    });
    await waitFor(() => {
      expect(screen.getByText("Sender m1")).toBeInTheDocument();
    });

    // m3 is already the newest; `next` has nowhere to go.
    await act(async () => {
      controls?.goToMessage("next");
      await Promise.resolve();
    });
    expect(expandedMessages()).toHaveLength(1);
  });
});

describe("per-message actions", () => {
  it("offers ONE reply arrow and a ⋮ per expanded message — Gmail's shape (C-08)", async () => {
    const user = userEvent.setup();
    const { props } = renderConversation();
    await waitFor(() => {
      expect(screen.getByText("Sender m3")).toBeInTheDocument();
    });
    // Until the thread's rows land the open message renders collapsed; the
    // actions belong to the EXPANDED rendering.
    await waitFor(() => {
      expect(expandedMessages()).toHaveLength(1);
    });
    const message = screen.getByText("Sender m3").closest<HTMLElement>("[data-message-id]")!;

    // The arrow, named for a screen reader and a hover alike.
    const reply = within(message).getByRole("button", { name: /^responder$/i });
    expect(reply).toHaveAttribute("title", "Responder");
    // No text pills for reply-all / forward on the message itself...
    expect(within(message).queryByRole("button", { name: /responder a todos/i })).not.toBeInTheDocument();
    expect(within(message).queryByRole("button", { name: /^reenviar$/i })).not.toBeInTheDocument();

    // ...they are one click away in the ⋮, and act on THIS message.
    await user.click(within(message).getByRole("button", { name: /más acciones/i }));
    await user.click(screen.getByRole("menuitem", { name: /^reenviar$/i }));
    expect(props.onForward).toHaveBeenCalledWith(expect.objectContaining({ id: "m3" }));

    await user.click(within(message).getByRole("button", { name: /más acciones/i }));
    await user.click(screen.getByRole("menuitem", { name: /responder a todos/i }));
    expect(props.onReply).toHaveBeenCalledWith(expect.objectContaining({ id: "m3" }), true);
  });

  it("is reachable by keyboard: focus the arrow, Enter replies", async () => {
    const user = userEvent.setup();
    const { props } = renderConversation();
    await waitFor(() => {
      expect(screen.getByText("Sender m3")).toBeInTheDocument();
    });
    await waitFor(() => {
      expect(expandedMessages()).toHaveLength(1);
    });
    const message = screen.getByText("Sender m3").closest<HTMLElement>("[data-message-id]")!;
    within(message).getByRole("button", { name: /^responder$/i }).focus();
    await user.keyboard("{Enter}");
    expect(props.onReply).toHaveBeenCalledWith(expect.objectContaining({ id: "m3" }), false);
  });

  it("replies to the message whose button was pressed, not to the thread", async () => {
    const user = userEvent.setup();
    const { props } = renderConversation();
    await waitFor(() => {
      expect(screen.getByText("Sender m1")).toBeInTheDocument();
    });

    // Expand the OLDEST message and reply from it.
    await user.click(screen.getByText("Sender m1"));
    await waitFor(() => {
      expect(screen.getAllByRole("button", { name: /^responder$/i }).length).toBeGreaterThan(1);
    });

    const replyButtons = screen.getAllByRole("button", { name: /^responder$/i });
    await user.click(replyButtons[0]!);

    // The FIRST reply button belongs to m1 — the oldest, rendered at the top.
    expect(props.onReply).toHaveBeenCalledWith(
      expect.objectContaining({ id: "m1" }),
      false,
    );
  });
});

/**
 * C-09: which message the thread's reply verbs act on.
 *
 * The verbs themselves left this component — they are the pane's pinned strip
 * now (`ReplyRow`), because a row pinned with `position: sticky` inside this
 * scrolling column stopped short of the pane's bottom padding and the message
 * showed through the gap. What this component still owns, and all it owns, is
 * the ANSWER to "reply to what": the newest message, and whether reply-all
 * would reach anyone a plain reply would not.
 *
 * So these cases assert the published value rather than a rendered button. The
 * button is `ReplyRow`'s and is tested there; the decision is here.
 */
describe("the published reply target (C-09)", () => {
  it("names the NEWEST message of the thread", async () => {
    const onReplyTarget = vi.fn();
    renderConversation({ onReplyTarget });
    await waitFor(() => {
      expect(screen.getByText("Sender m1")).toBeInTheDocument();
    });
    await waitFor(() => {
      expect(onReplyTarget).toHaveBeenLastCalledWith(
        expect.objectContaining({ newest: expect.objectContaining({ id: "m3" }) }),
      );
    });
  });

  it("says reply-all is pointless when the newest message had one party", async () => {
    // It would build the identical draft, and Gmail omits it too.
    const onReplyTarget = vi.fn();
    renderConversation({ onReplyTarget });
    await waitFor(() => {
      expect(onReplyTarget).toHaveBeenLastCalledWith(
        expect.objectContaining({ severalRecipients: false }),
      );
    });
  });

  it("says reply-all is meaningful when the newest message had several", async () => {
    const wide = withBody(
      email("m3", "2026-08-03T10:00:00Z", {
        to: [
          { name: "Ana", email: "ana@example.com" },
          { name: "Carlos", email: "carlos@example.com" },
        ],
      }),
      "the newest message",
    );
    const onReplyTarget = vi.fn();
    renderConversation({ openEmail: wide, rows: [M1, M2, wide], onReplyTarget });
    await waitFor(() => {
      expect(onReplyTarget).toHaveBeenLastCalledWith(
        expect.objectContaining({ severalRecipients: true }),
      );
    });
  });

  it("publishes nothing until the membership is COMPLETE", () => {
    /*
     * The guard the row carried when it rendered here. A thread still loading
     * its rows must not produce a footer, or the verbs would momentarily act
     * on whichever message happened to have arrived.
     */
    const onReplyTarget = vi.fn();
    renderConversation({ onReplyTarget });
    // Synchronously, before any fetch resolves.
    expect(onReplyTarget).toHaveBeenCalledWith(undefined);
    expect(onReplyTarget).not.toHaveBeenCalledWith(
      expect.objectContaining({ newest: expect.anything() }),
    );
  });

  it("withdraws the target when the conversation goes away", async () => {
    // A pane still holding a target from a closed conversation would draw a
    // footer for mail nobody is looking at.
    const onReplyTarget = vi.fn();
    renderConversation({ onReplyTarget });
    await waitFor(() => {
      expect(onReplyTarget).toHaveBeenLastCalledWith(
        expect.objectContaining({ newest: expect.anything() }),
      );
    });
    cleanup();
    expect(onReplyTarget).toHaveBeenLastCalledWith(undefined);
  });
});

describe("degrading honestly", () => {
  it("still shows the opened message when the thread's rows fail to load", async () => {
    const client = new JmapClient({ username: "u", password: "p" });
    vi.spyOn(client, "call").mockRejectedValue(new Error("network down"));

    render(
      <I18nProvider locale="es">
        <ConversationView
          openEmail={withBody(M3, "the newest message")}
          thread={THREAD}
          client={client}
          accountId={ACCOUNT}
          signImageUrls={vi.fn().mockResolvedValue(new Map())}
          allowRemoteImages
          autoLoadImages={false}
          onReply={vi.fn()}
          onForward={vi.fn()}
          onMarkRead={vi.fn()}
        />
      </I18nProvider>,
    );

    // Never a broken pane: the message the user opened is there, and the
    // failure is stated rather than presented as a one-message thread.
    await waitFor(() => {
      expect(screen.getByText("Sender m3")).toBeInTheDocument();
    });
    await waitFor(() => {
      expect(screen.getByText(/no se pudo cargar el resto/i)).toBeInTheDocument();
    });
  });
});

/**
 * The inline box stays in the FLOW, and that is deliberate.
 *
 * Gmail pins the reply PILLS to the foot of the pane — they are `ReplyRow`
 * now, a real last child of the pane's column outside this scroller — but
 * puts the BOX in the flow, where it scrolls with the thread. A pinned compose
 * box would eat half the reader and pin what you are writing over what you are
 * answering.
 */
describe("the inline box scrolls with the thread", () => {
  const BOX = <div data-testid="inline-box">a reply in progress</div>;

  it("lands inside the conversation column, after the last message", async () => {
    renderConversation({ inlineCompose: BOX });
    const box = await screen.findByTestId("inline-box");
    expect(box.parentElement?.className).toMatch(/conversation/i);
    const newest = screen.getByText("the newest message");
    expect(
      newest.compareDocumentPosition(box) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });

  it("still publishes a reply target — the PANE decides to hide its strip", async () => {
    /*
     * This component does not know a composer exists. It reports what the
     * thread is; `ReadingPane` is what drops the pinned strip while a box is
     * open, because the strip is the pane's. Keeping the target published is
     * what lets the strip come straight back on discard or send.
     */
    const onReplyTarget = vi.fn();
    renderConversation({ inlineCompose: BOX, onReplyTarget });
    await waitFor(() => {
      expect(onReplyTarget).toHaveBeenLastCalledWith(
        expect.objectContaining({ newest: expect.objectContaining({ id: "m3" }) }),
      );
    });
  });
});

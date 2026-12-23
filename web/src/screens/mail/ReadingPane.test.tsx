import { describe, expect, it, vi } from "vitest";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { JmapClient } from "@muu/core/api/jmap";
import { I18nProvider } from "../../i18n/I18nProvider";
import { KEYWORD_FLAGGED, type Email, type Mailbox } from "@muu/core/mail/types";
import { PrefsProvider } from "../../mail/PrefsProvider";
import { DEFAULT_PREFS, type Prefs } from "@muu/core/mail/prefs";
import { ReadingPane, type ReadingPaneProps } from "./ReadingPane";

/**
 * The reader's E2 surfaces.
 *
 * What is proved here is the behaviour a pure module cannot: that the Spam
 * banner appears exactly in Junk, that the remote-image opt-in is UNREACHABLE
 * there (canon §4.1.9 — the acceptance criterion with a security consequence),
 * that the unsubscribe control routes a `mailto:` to our composer and an http
 * URL to a hardened new tab, and that the completed toolbar exists and is
 * wired.
 *
 * jsdom implements neither `<dialog>`'s modal behaviour nor `window.print`;
 * both are stubbed with the one behaviour the component logic reads, and what
 * only a browser can verify (the focus trap, that printing prints one message)
 * is left to a browser.
 */
if (typeof HTMLDialogElement !== "undefined") {
  HTMLDialogElement.prototype.showModal = function showModal(this: HTMLDialogElement) {
    this.open = true;
  };
  HTMLDialogElement.prototype.close = function close(this: HTMLDialogElement) {
    if (!this.open) return;
    this.open = false;
    this.dispatchEvent(new Event("close"));
  };
}

function mailbox(id: string, role: Mailbox["role"], name: string): Mailbox {
  return {
    id,
    name,
    parentId: null,
    role,
    sortOrder: 0,
    totalEmails: 1,
    unreadEmails: 0,
    totalThreads: 1,
    unreadThreads: 0,
    isSubscribed: true,
    myRights: {
      mayReadItems: true,
      mayAddItems: true,
      mayRemoveItems: true,
      maySetSeen: true,
      maySetKeywords: true,
      mayCreateChild: true,
      mayRename: true,
      mayDelete: true,
      maySubmit: true,
    },
  };
}

const MAILBOXES = [
  mailbox("inbox", "inbox", "Inbox"),
  mailbox("junk", "junk", "Junk"),
  mailbox("archive", "archive", "Archive"),
];

function message(overrides: Partial<Email> = {}): Email {
  return {
    id: "m1",
    blobId: "b1",
    mailboxIds: { inbox: true },
    keywords: {},
    subject: "A subject",
    from: [{ name: "Ana", email: "ana@example.com" }],
    receivedAt: "2026-08-20T10:00:00Z",
    // A body with a remote image, so the block/unblock path is exercised.
    htmlBody: [
      {
        partId: "1",
        blobId: null,
        size: 20,
        name: null,
        type: "text/html",
        charset: "utf-8",
        disposition: null,
        cid: null,
        language: null,
        location: null,
      },
    ],
    bodyValues: {
      "1": {
        value: '<p>hi</p><img src="https://tracker.example/pixel.gif" alt="">',
        isEncodingProblem: false,
        isTruncated: false,
      },
    },
    ...overrides,
  };
}

function renderPane(
  overrides: Partial<ReadingPaneProps> = {},
  /*
   * prefs v2: the reader reads `defaultReplyBehavior` from the provider rather
   * than from a prop, so a test that cares about it seeds one. Omitted, there
   * is NO provider and `usePrefs` returns its documented fallback — which is
   * why every case below keeps working unchanged, at Gmail's own default.
   */
  prefs?: Prefs,
) {
  const props: ReadingPaneProps = {
    email: message(),
    thread: undefined,
    isLoading: false,
    error: undefined,
    onClose: vi.fn(),
    client: new JmapClient({ username: "u", password: "p" }),
    accountId: "a",
    onReply: vi.fn(),
    onReplyAll: vi.fn(),
    onForward: vi.fn(),
    onArchive: vi.fn(),
    onDelete: vi.fn(),
    deleteIsPermanent: false,
    onToggleFlag: vi.fn(),
    onMove: vi.fn(),
    onMarkUnread: vi.fn(),
    onToggleSpam: vi.fn(),
    onUnsubscribeByMail: vi.fn(),
    mailboxes: MAILBOXES,
    currentMailboxId: "inbox",
    inJunk: false,
    onNextMessage: vi.fn(),
    onPreviousMessage: vi.fn(),
    /*
     * E1: these cases exercise the SINGLE-MESSAGE reader, so conversation view
     * is off by default here. The conversation path has its own suite
     * (ConversationView.test.tsx); leaving it on would make every assertion
     * below depend on a thread fetch this suite does not stub.
     */
    conversationView: false,
    onReplyToMessage: vi.fn(),
    onForwardMessage: vi.fn(),
    onMarkMessagesRead: vi.fn(),
    onConversationControls: vi.fn(),
    ...overrides,
  };
  /*
   * The locale is PINNED to Spanish rather than left to jsdom's navigator.
   * Spanish is the pilot's language and the primary locale, and an assertion
   * that silently followed the environment's default would pass on a machine
   * where nobody had checked the Spanish strings existed at all.
   */
  const pane = <ReadingPane {...props} />;
  render(
    <I18nProvider locale="es">
      {prefs === undefined ? (
        pane
      ) : (
        <PrefsProvider
          client={undefined}
          session={undefined}
          accountId="a"
          initialPrefs={prefs}
        >
          {pane}
        </PrefsProvider>
      )}
    </I18nProvider>,
  );
  return props;
}

describe("the Spam banner and its consequences (canon §4.1.9)", () => {
  it("shows no banner in an ordinary folder", () => {
    renderPane();
    expect(screen.queryByText(/en Spam|in Spam/i)).not.toBeInTheDocument();
  });

  it("shows the banner and a Not-spam action in Junk", () => {
    renderPane({ inJunk: true, currentMailboxId: "junk" });
    expect(screen.getByText("Este mensaje está en Spam")).toBeInTheDocument();
    // Twice on purpose: once in the banner (where the user is looking) and
    // once in the toolbar (where the verb lives in every other folder).
    expect(screen.getAllByRole("button", { name: /no es spam/i })).toHaveLength(2);
  });

  /*
   * THE security-relevant acceptance criterion. In Spam the images are not
   * merely blocked-with-an-offer: there must be NO control at all, because a
   * remote fetch from a message in Spam is a delivery receipt to a spammer.
   */
  it("offers the remote-image unblock outside Junk", () => {
    renderPane();
    expect(screen.getByRole("button", { name: /mostrar imágenes/i })).toBeInTheDocument();
  });

  it("removes the remote-image unblock entirely inside Junk", () => {
    renderPane({ inJunk: true, currentMailboxId: "junk" });
    expect(screen.queryByRole("button", { name: /mostrar imágenes/i })).not.toBeInTheDocument();
  });

  it("still SAYS the images are hidden in Junk, rather than going silent", () => {
    renderPane({ inJunk: true, currentMailboxId: "junk" });
    // Silence would read as a rendering bug; the count and the reason stay.
    expect(screen.getByText(/nunca se cargan/i)).toBeInTheDocument();
  });

  it("labels the spam control 'Not spam' in Junk and 'Report spam' outside", async () => {
    const user = userEvent.setup();
    const props = renderPane();
    await user.click(screen.getByRole("button", { name: /^marcar como spam$/i }));
    expect(props.onToggleSpam).toHaveBeenCalledTimes(1);
  });
});

describe("the completed toolbar (E2 item 3)", () => {
  /*
   * P0-6 rebuilt this row as icons with the rest in a ⋮ (canon 07 §6), so
   * where each verb LIVES is part of what these tests pin: the eight the canon
   * names are one click away, and nothing was lost in the move.
   */
  it("puts the canonical verbs in the icon row", () => {
    renderPane();
    // "Back" is the header's ✕, not a second control in this row — see the
    // comment where the canon's ← would have gone.
    expect(screen.getByRole("button", { name: /^archivar$/i })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /spam/i })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /mover a la papelera|eliminar/i })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /marcar como no leído/i })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /mover a una carpeta/i })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /más acciones/i })).toBeInTheDocument();
  });

  it("keeps star, print and view-original — one click away, in the ⋮", async () => {
    const user = userEvent.setup();
    renderPane();
    // Not in the row: an icon for "view original" is a glyph nobody
    // recognises, which is what the menu is for.
    expect(screen.queryByRole("button", { name: /ver original/i })).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: /más acciones/i }));
    expect(screen.getByRole("menuitem", { name: /^destacar$/i })).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: /^imprimir$/i })).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: /ver original/i })).toBeInTheDocument();
  });

  it("keeps the reply verbs as WORDS — they are the reader's primary actions", () => {
    renderPane();
    expect(screen.getByRole("button", { name: /^responder$/i })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /responder a todos/i })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^reenviar$/i })).toBeInTheDocument();
  });

  it("keeps the row SHORT — the whole point of the change", () => {
    /*
     * The defect was sixteen text buttons wrapping into two rows in a 520px
     * reader. A count is a crude assertion, but it is the one that fails if
     * someone adds "just one more" verb back into the row — which is exactly
     * how the sixteen accumulated.
     */
    renderPane({ onSnooze: vi.fn(), onToggleMute: vi.fn(), onBlockSender: vi.fn() });
    const bar = screen.getByRole("toolbar", { name: /más acciones/i });
    expect(within(bar).getAllByRole("button").length).toBeLessThanOrEqual(9);
  });

  it("does not repeat the download-original under each message (C-04)", () => {
    /*
     * It used to render under EVERY message's attachment list, so a
     * six-message conversation put a diagnostic six times between the reader
     * and the next message. It lives once now, in the ⋮.
     */
    renderPane();
    expect(
      screen.queryByRole("button", { name: /descargar el mensaje original/i }),
    ).not.toBeInTheDocument();
  });

  /*
   * `aria-pressed` rather than only a flipped label: it is what tells a screen
   * reader whether the message is starred RIGHT NOW, where a label alone only
   * says what the next press would do.
   */
  it("announces the star as a toggle in its current state", async () => {
    const user = userEvent.setup();
    renderPane({ email: message({ keywords: { [KEYWORD_FLAGGED]: true } }) });
    await user.click(screen.getByRole("button", { name: /más acciones/i }));
    const star = screen.getByRole("menuitem", { name: /quitar el destaque/i });
    expect(star).toHaveAttribute("aria-pressed", "true");
  });

  it("calls window.print for the print item", async () => {
    const user = userEvent.setup();
    const print = vi.fn();
    vi.stubGlobal("print", print);
    renderPane();
    await user.click(screen.getByRole("button", { name: /más acciones/i }));
    await user.click(screen.getByRole("menuitem", { name: /^imprimir$/i }));
    expect(print).toHaveBeenCalledTimes(1);
    vi.unstubAllGlobals();
  });

  it("disables next/previous at the ends rather than hiding them", () => {
    renderPane({ onNextMessage: undefined, onPreviousMessage: undefined });
    expect(screen.getByRole("button", { name: /mensaje siguiente/i })).toBeDisabled();
    expect(screen.getByRole("button", { name: /mensaje anterior/i })).toBeDisabled();
  });

  it("navigates with the next/previous buttons when there is somewhere to go", async () => {
    const user = userEvent.setup();
    const props = renderPane();
    await user.click(screen.getByRole("button", { name: /mensaje siguiente/i }));
    expect(props.onNextMessage).toHaveBeenCalledTimes(1);
  });
});

describe("unsubscribe (E2 item 6)", () => {
  it("renders nothing when the message offers no List-Unsubscribe", () => {
    renderPane();
    expect(screen.queryByRole("button", { name: /cancelar la suscripción/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /cancelar la suscripción/i })).not.toBeInTheDocument();
  });

  it("opens the composer prefilled from a mailto: URI", async () => {
    const user = userEvent.setup();
    const props = renderPane({
      email: message({
        headers: [
          {
            name: "List-Unsubscribe",
            value: "<mailto:leave@list.example?subject=stop>",
          },
        ],
      }),
    });
    await user.click(screen.getByRole("button", { name: /cancelar la suscripción/i }));
    expect(props.onUnsubscribeByMail).toHaveBeenCalledWith("leave@list.example", "stop", undefined);
  });

  /*
   * A cross-origin unsubscribe link opened without `noopener` hands the
   * sender's page a handle on ours. Both tokens are asserted because either
   * one alone is insufficient in some engines.
   */
  it("opens an http-only unsubscribe in a hardened new tab", () => {
    renderPane({
      email: message({
        headers: [{ name: "List-Unsubscribe", value: "<https://list.example/u?k=1>" }],
      }),
    });
    const link = screen.getByRole("link", { name: /cancelar la suscripción/i });
    expect(link).toHaveAttribute("href", "https://list.example/u?k=1");
    expect(link).toHaveAttribute("target", "_blank");
    expect(link.getAttribute("rel")).toContain("noopener");
    expect(link.getAttribute("rel")).toContain("noreferrer");
  });

  it("names the list in the accessible label when List-ID says so", () => {
    renderPane({
      email: message({
        headers: [
          { name: "List-Unsubscribe", value: "<https://l.example/u>" },
          { name: "List-ID", value: "Muu News <news.l.example>" },
        ],
      }),
    });
    expect(
      screen.getByRole("link", { name: /cancelar la suscripción a muu news/i }),
    ).toBeInTheDocument();
  });
});

/**
 * E4 — the reader's triage controls and the muted badge (canon §2.2).
 *
 * The badge and the button's wording read from the SAME flag, which is the
 * property worth pinning: a header saying "Silenciada" beside a button offering
 * to mute is the kind of contradiction a user cannot resolve.
 */
describe("E4: snooze and mute in the reader", () => {
  it("shows no triage controls when the server has no capability", () => {
    renderPane();
    expect(screen.queryByRole("button", { name: /posponer/i })).toBeNull();
    expect(screen.queryByRole("button", { name: /silenciar/i })).toBeNull();
  });

  it("offers snooze and mute once the capability is wired", async () => {
    const user = userEvent.setup();
    renderPane({ onSnooze: vi.fn(), onToggleMute: vi.fn() });
    // P0-6: snooze keeps a slot in the icon row (canon 07 §6 lists it); mute
    // moved to the ⋮, where the verbs without a recognisable glyph live.
    expect(screen.getByRole("button", { name: /posponer hasta/i })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: /más acciones/i }));
    expect(screen.getByRole("menuitem", { name: /^silenciar$/i })).toBeInTheDocument();
  });

  it("badges a muted conversation in WORDS, with the consequence spelled out", () => {
    renderPane({ onToggleMute: vi.fn(), isMuted: true });
    const badge = screen.getByText(/^silenciada$/i);
    // Not "this conversation is quiet" — the fact that matters is that its
    // replies skip the inbox entirely, and the title says exactly that.
    expect(badge).toHaveAttribute("title", expect.stringMatching(/saltean la bandeja/i));
  });

  it("keeps the badge and the menu item agreeing about the same fact", async () => {
    const user = userEvent.setup();
    renderPane({ onToggleMute: vi.fn(), isMuted: true });
    expect(screen.getByText(/^silenciada$/i)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: /más acciones/i }));
    // The item says what the CLICK will do, which is the opposite of the state
    // the badge reports.
    expect(screen.getByRole("menuitem", { name: /dejar de silenciar/i })).toBeInTheDocument();
    expect(screen.queryByRole("menuitem", { name: /^silenciar$/i })).toBeNull();
  });

  it("shows no badge on an unmuted conversation", () => {
    renderPane({ onToggleMute: vi.fn(), isMuted: false });
    expect(screen.queryByText(/^silenciada$/i)).toBeNull();
  });

  it("offers unsnooze only where there is something snoozed", () => {
    renderPane({ onSnooze: vi.fn() });
    expect(screen.queryByRole("button", { name: /traer ahora/i })).toBeNull();

    renderPane({ onSnooze: vi.fn(), onUnsnooze: vi.fn() });
    expect(screen.getByRole("button", { name: /traer ahora/i })).toBeInTheDocument();
  });

  it("mutes the conversation on click", async () => {
    const user = userEvent.setup();
    const onToggleMute = vi.fn();
    renderPane({ onToggleMute });
    await user.click(screen.getByRole("button", { name: /más acciones/i }));
    await user.click(screen.getByRole("menuitem", { name: /^silenciar$/i }));
    expect(onToggleMute).toHaveBeenCalledTimes(1);
  });
});

describe("blocking the sender (E6, canon §2.2)", () => {
  it("is absent when the server has no filter capability", async () => {
    // A block writes a Sieve rule, so without the capability the control has
    // nothing to write — it is removed, not disabled. Checked INSIDE the open
    // menu (P0-6 moved it there), because an absence in a closed menu would
    // pass whatever the code did.
    const user = userEvent.setup();
    renderPane();
    await user.click(screen.getByRole("button", { name: /más acciones/i }));
    expect(
      screen.queryByRole("menuitem", { name: "Bloquear al remitente" }),
    ).not.toBeInTheDocument();
  });

  it("blocks the FROM address, which is the identity the reader shows", async () => {
    const user = userEvent.setup();
    const onBlockSender = vi.fn();
    renderPane({ onBlockSender });
    // P0-6: the block moved into the ⋮ — a verb with no glyph anyone reads.
    await user.click(screen.getByRole("button", { name: /más acciones/i }));
    await user.click(screen.getByRole("menuitem", { name: "Bloquear al remitente" }));
    expect(onBlockSender).toHaveBeenCalledWith("ana@example.com");
  });

  it("prefers From over Sender — a list posting must not block every author", async () => {
    const user = userEvent.setup();
    const onBlockSender = vi.fn();
    renderPane({
      onBlockSender,
      email: message({
        from: [{ name: "Ana", email: "Ana@Example.com" }],
        sender: [{ name: "La lista", email: "bounces@list.example" }],
      }),
    });
    // P0-6: the block moved into the ⋮ — a verb with no glyph anyone reads.
    await user.click(screen.getByRole("button", { name: /más acciones/i }));
    await user.click(screen.getByRole("menuitem", { name: "Bloquear al remitente" }));
    // Lowercased, because a header's casing is not identity.
    expect(onBlockSender).toHaveBeenCalledWith("ana@example.com");
  });

  it("falls back to Sender when there is no From at all", async () => {
    const user = userEvent.setup();
    const onBlockSender = vi.fn();
    renderPane({
      onBlockSender,
      email: message({ from: null, sender: [{ name: null, email: "s@example.com" }] }),
    });
    // P0-6: the block moved into the ⋮ — a verb with no glyph anyone reads.
    await user.click(screen.getByRole("button", { name: /más acciones/i }));
    await user.click(screen.getByRole("menuitem", { name: "Bloquear al remitente" }));
    expect(onBlockSender).toHaveBeenCalledWith("s@example.com");
  });

  it("renders nothing when neither header carries an address", async () => {
    // A block with nothing to block is not an action.
    const user = userEvent.setup();
    renderPane({ onBlockSender: vi.fn(), email: message({ from: null, sender: null }) });
    await user.click(screen.getByRole("button", { name: /más acciones/i }));
    expect(
      screen.queryByRole("menuitem", { name: "Bloquear al remitente" }),
    ).not.toBeInTheDocument();
  });
});

describe("suspicious mail outside Junk (E10, canon §4.1.15)", () => {
  const suspicious = () => message({ "muu:suspicious": true });

  it("shows the warning banner with a report-spam action", () => {
    renderPane({ email: suspicious() });
    expect(screen.getByText("Este mensaje parece spam")).toBeInTheDocument();
    // Twice on purpose, like Junk's pair: the banner (where the user is
    // looking) and the toolbar (where the verb always lives).
    expect(screen.getAllByRole("button", { name: /marcar como spam/i })).toHaveLength(2);
  });

  it("keeps every other affordance — the banner degrades, it does not hide", () => {
    renderPane({ email: suspicious() });
    // Reply stays primary; archive, delete, move all remain. Spot-check the
    // representative pair rather than the whole toolbar.
    expect(screen.getByRole("button", { name: "Responder" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Archivar" })).toBeInTheDocument();
  });

  it("removes the remote-image unblock entirely, exactly like Junk", () => {
    renderPane({ email: suspicious() });
    expect(screen.queryByRole("button", { name: /mostrar imágenes/i })).not.toBeInTheDocument();
    // The count is still stated — silence would read as a rendering bug.
    expect(screen.getByText(/imagen/i)).toBeInTheDocument();
  });

  it("wins over imagesPolicy 'always': the preference cannot override the stance", () => {
    renderPane({ email: suspicious(), autoLoadImages: true });
    const frame = document.querySelector("iframe");
    expect(frame).not.toBeNull();
    // The tracker URL from the fixture must be unfetchable: not in the doc.
    expect(frame?.getAttribute("srcdoc") ?? "").not.toContain("tracker.example");
  });

  it("does not double-banner inside Junk — the spam banner already says it", () => {
    renderPane({ email: suspicious(), inJunk: true, currentMailboxId: "junk" });
    expect(screen.getByText("Este mensaje está en Spam")).toBeInTheDocument();
    expect(screen.queryByText("Este mensaje parece spam")).not.toBeInTheDocument();
  });

  it("treats an absent verdict as clean — old cache entries and list rows", () => {
    renderPane(); // the fixture has no muu:suspicious at all
    expect(screen.queryByText("Este mensaje parece spam")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: /mostrar imágenes/i })).toBeInTheDocument();
  });
});

describe("the sanitize chokepoint holds for cache-shaped bodies (E10 / D-4, E9b)", () => {
  /*
   * An offline body re-renders from IndexedDB as an Email object fed through
   * the SAME props as a network response — there is no separate "cached"
   * render path. This test feeds the reader a poisoned Email of exactly that
   * shape (script, event handler, external image) and pins that the rendered
   * frame contains none of it: a poisoned cache entry is still sanitized ON
   * RENDER, never trusted for having been stored by us.
   */
  it("sanitizes a poisoned body on render rather than trusting the cache", () => {
    renderPane({
      email: message({
        bodyValues: {
          "1": {
            value:
              '<p>ok</p><script>document.title="pwned"</script>' +
              '<img src="https://evil.example/x.gif" onerror="fetch(\'https://evil.example/c\')">' +
              '<div style="background: url(https://evil.example/css)">t</div>',
            isEncodingProblem: false,
            isTruncated: false,
          },
        },
      }),
    });
    const frame = document.querySelector("iframe");
    expect(frame).not.toBeNull();
    const doc = frame?.getAttribute("srcdoc") ?? "";
    expect(doc).not.toContain("<script");
    expect(doc).not.toContain("onerror");
    expect(doc).not.toContain("evil.example");
    expect(doc).toContain("ok");
    // The frame's sandbox is the layer that holds if the sanitizer fails.
    expect(frame?.getAttribute("sandbox")).toBe("allow-popups allow-popups-to-escape-sandbox");
  });
});

/**
 * `defaultReplyBehavior` (prefs v2, canon §2.3).
 *
 * Gmail's shape exactly: the preference chooses which reply is PRIMARY and the
 * other stays on screen as a secondary. The `r` key follows the same value in
 * `MailScreen`, so the button the eye lands on and the key the hand reaches for
 * always agree.
 */
describe("the default reply behaviour", () => {
  /**
   * The reply verbs, in DOM order.
   *
   * The assertion used to read a `primaryAction` class off them: the row had a
   * filled primary button and two outlined secondaries. Both readers share
   * `ReplyRow` now and it uses Gmail's outlined pills throughout, because
   * Gmail's reader has no filled reply button — the emphasis IS the order, and
   * a colour that said "this one" on top of an order that already said it was
   * one claim made twice.
   *
   * So what is asserted is what the preference actually means. The ORDER is
   * the whole of its effect, and the next case pins the part that matters more:
   * both verbs stay reachable either way.
   */
  function replyVerbs(): readonly string[] {
    return screen
      .getAllByRole("button")
      .map((button) => button.textContent ?? "")
      .filter((label) => /^Responder( a todos)?$/.test(label));
  }

  it("puts plain reply FIRST by default — Gmail's own choice", () => {
    renderPane();
    expect(replyVerbs()).toEqual(["Responder", "Responder a todos"]);
  });

  it("promotes reply-all to first when the preference says so", () => {
    renderPane({}, { ...DEFAULT_PREFS, defaultReplyBehavior: "replyAll" });
    expect(replyVerbs()).toEqual(["Responder a todos", "Responder"]);
  });

  it("NEVER removes the other verb — the setting moves emphasis, not controls", async () => {
    /*
     * P4: a preference must not make a control disappear when the action is
     * still available. Both handlers stay reachable in either configuration,
     * which is why this is an order swap and not a conditional render.
     */
    const user = userEvent.setup();
    const props = renderPane({}, { ...DEFAULT_PREFS, defaultReplyBehavior: "replyAll" });

    await user.click(screen.getByRole("button", { name: "Responder" }));
    expect(props.onReply).toHaveBeenCalledTimes(1);

    await user.click(screen.getByRole("button", { name: "Responder a todos" }));
    expect(props.onReplyAll).toHaveBeenCalledTimes(1);
  });
});

/**
 * C-06: the thread header — Gmail's double chevron and "N de M".
 *
 * The chevron is drawn from what the conversation PUBLISHES, so these run
 * the real ConversationView under the pane with a stubbed client answering
 * the thread's rows, the way ConversationView.test does.
 */
describe("C-06: the thread header", () => {
  function threadClient(rows: readonly Email[]): JmapClient {
    const client = new JmapClient({ username: "u", password: "p" });
    vi.spyOn(client, "call").mockImplementation((invocations) => {
      const [name, args, id] = invocations[0] as [string, Record<string, unknown>, string];
      const ids = (args.ids ?? []) as readonly string[];
      const list = rows.filter((row) => ids.includes(row.id));
      return Promise.resolve({ methodResponses: [[name, { list }, id]] } as never);
    });
    return client;
  }

  const older: Email = {
    ...message({ id: "m0", receivedAt: "2026-08-19T10:00:00Z", keywords: { $seen: true } }),
    threadId: "t1",
  };
  const newest: Email = { ...message({ keywords: { $seen: true } }), threadId: "t1" };

  it("offers the double chevron for a real conversation, flipping aria-expanded", async () => {
    const user = userEvent.setup();
    renderPane({
      conversationView: true,
      email: newest,
      thread: { id: "t1", emailIds: ["m0", "m1"] },
      client: threadClient([older, newest]),
    });

    const chevron = await screen.findByRole("button", { name: /^expandir todo$/i });
    expect(chevron).toHaveAttribute("aria-expanded", "false");
    // The old text strip is gone.
    expect(screen.queryByText(/conversación con/i)).not.toBeInTheDocument();

    await user.click(chevron);
    const collapse = await screen.findByRole("button", { name: /^contraer todo$/i });
    expect(collapse).toHaveAttribute("aria-expanded", "true");
  });

  it("keeps no reply row at the TOP in conversation view — the pills are at the end (C-09)", async () => {
    renderPane({
      conversationView: true,
      email: newest,
      thread: { id: "t1", emailIds: ["m0", "m1"] },
      client: threadClient([older, newest]),
    });
    await screen.findByRole("button", { name: /^expandir todo$/i });
    const groups = screen.getAllByRole("group", { name: /^responder$/i });
    // Exactly one reply group, and it comes AFTER the toolbar, not before
    // the messages: the conversation's own pills.
    expect(groups).toHaveLength(1);
    const toolbar = screen.getByRole("toolbar", { name: /más acciones/i });
    expect(toolbar.compareDocumentPosition(groups[0]!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(within(groups[0]!).getByRole("button", { name: /^reenviar$/i })).toBeInTheDocument();
  });

  it("grows no chevron for a single message", async () => {
    renderPane({
      conversationView: true,
      email: newest,
      thread: { id: "t1", emailIds: ["m1"] },
      client: threadClient([newest]),
    });
    await screen.findByText("Ana");
    expect(screen.queryByRole("button", { name: /expandir todo/i })).not.toBeInTheDocument();
  });

  it("states the position as 'N de M' beside the arrows", () => {
    renderPane({ listPosition: { index: 8, total: 15287 } });
    expect(screen.getByText("8 de 15.287")).toBeInTheDocument();
  });

  it("states the index alone when the server did not count", () => {
    renderPane({ listPosition: { index: 8 } });
    expect(screen.getByText("8")).toBeInTheDocument();
    expect(screen.queryByText(/8 de/)).not.toBeInTheDocument();
  });
});

/**
 * C-07: the chips beside the subject — the folder, then the labels.
 */
describe("C-07: chips beside the subject", () => {
  it("shows the folder chip with Gmail's × that archives", async () => {
    const user = userEvent.setup();
    const props = renderPane();
    const heading = screen.getByRole("heading", { level: 1 });
    expect(within(heading).getByText("Bandeja de entrada")).toBeInTheDocument();
    await user.click(
      within(heading).getByRole("button", { name: /quitar de bandeja de entrada/i }),
    );
    expect(props.onArchive).toHaveBeenCalledTimes(1);
  });

  it("gives a non-inbox folder its chip without the ×", () => {
    renderPane({ email: message({ mailboxIds: { archive: true } }) });
    const heading = screen.getByRole("heading", { level: 1 });
    expect(within(heading).getByText("Archivo")).toBeInTheDocument();
    expect(within(heading).queryByRole("button", { name: /quitar de/i })).not.toBeInTheDocument();
  });

  it("shows the open message's labels as chips, after the folder", () => {
    renderPane({
      email: message({ keywords: { "$label:work": true } }),
      labels: [{ keyword: "$label:work", name: "Trabajo", colorId: "blue", visibility: "show" }],
      onSelectLabel: vi.fn(),
    });
    const heading = screen.getByRole("heading", { level: 1 });
    const folder = within(heading).getByText("Bandeja de entrada");
    const label = within(heading).getByRole("button", { name: /trabajo/i });
    expect(folder.compareDocumentPosition(label) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });
});

/**
 * The back arrow, and the fact that it and the ✕ are EXCLUSIVE.
 *
 * Canon 07 §6 lists a ← first in the reader's toolbar. Gmail's reader always
 * replaces the list, so it always has one; ours runs in three modes, and the
 * two split modes keep the list on screen with a ✕ beside the prev/next
 * arrows. Rendering both would put two controls named "Volver a la lista"
 * within a few centimetres of each other, which is not parity.
 *
 * So there is exactly one way out at a time, and these cases pin which.
 */
describe("the back arrow (canon 07 §6)", () => {
  function withReadingPane(mode: Prefs["readingPane"]): Prefs {
    return { ...DEFAULT_PREFS, readingPane: mode };
  }

  it("leads the toolbar with ← when the reader replaced the list", () => {
    renderPane({}, withReadingPane("none"));
    const bar = screen.getByRole("toolbar", { name: /más acciones/i });
    const buttons = within(bar).getAllByRole("button");
    expect(buttons[0]).toHaveAccessibleName(/volver a la lista/i);
  });

  it("puts it BEFORE archive, not merely somewhere in the row", () => {
    renderPane({}, withReadingPane("none"));
    const bar = screen.getByRole("toolbar", { name: /más acciones/i });
    const back = within(bar).getByRole("button", { name: /volver a la lista/i });
    const archive = within(bar).getByRole("button", { name: /^archivar$/i });
    expect(
      back.compareDocumentPosition(archive) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });

  it("takes the same path as `u` — the host's close handler", async () => {
    const user = userEvent.setup();
    const props = renderPane({}, withReadingPane("none"));
    const bar = screen.getByRole("toolbar", { name: /más acciones/i });
    await user.click(within(bar).getByRole("button", { name: /volver a la lista/i }));
    expect(props.onClose).toHaveBeenCalledTimes(1);
  });

  it("stands the header ✕ down in that mode — one way out, not two", () => {
    renderPane({}, withReadingPane("none"));
    expect(screen.getAllByRole("button", { name: /volver a la lista/i })).toHaveLength(1);
  });

  it.each(["right", "bottom"] as const)(
    "is absent in the %s split, where the ✕ is the way out",
    (mode) => {
      renderPane({}, withReadingPane(mode));
      const bar = screen.getByRole("toolbar", { name: /más acciones/i });
      expect(
        within(bar).queryByRole("button", { name: /volver a la lista/i }),
      ).not.toBeInTheDocument();
      // The ✕ is still there, outside the toolbar, and still the only one.
      expect(screen.getAllByRole("button", { name: /volver a la lista/i })).toHaveLength(1);
    },
  );
});

/**
 * The inline compose box, and what it replaces (canon 07 §7).
 *
 * Gmail's reply opens at the foot of the conversation, not in the corner card,
 * and the controls that START a reply stand down while one is being written.
 * This pane hosts the box in the single-message case; the thread's own foot is
 * `ConversationView`'s (its suite covers that half).
 */
describe("the inline compose box", () => {
  const BOX = <div data-testid="inline-box">a reply in progress</div>;

  it("renders it under the body, in the single-message reader", () => {
    renderPane({ inlineCompose: BOX });
    expect(screen.getByTestId("inline-box")).toBeInTheDocument();
  });

  it("stands the Responder / Reenviar row down while it is open", () => {
    renderPane({ inlineCompose: BOX });
    expect(screen.queryByRole("button", { name: /^responder$/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^reenviar$/i })).not.toBeInTheDocument();
  });

  it("brings the row back when the box is gone", () => {
    renderPane();
    expect(screen.getByRole("button", { name: /^responder$/i })).toBeInTheDocument();
    expect(screen.queryByTestId("inline-box")).not.toBeInTheDocument();
  });

  it("leaves the toolbar's verbs alone — they act on the conversation", () => {
    renderPane({ inlineCompose: BOX });
    const bar = screen.getByRole("toolbar", { name: /más acciones/i });
    expect(within(bar).getByRole("button", { name: /^archivar$/i })).toBeInTheDocument();
  });
});

/**
 * Where the reply verbs LIVE — the pilot screenshot finding (2026-09-10).
 *
 * Gmail pins them to the foot of the reading pane; ours had drifted to the
 * top, under the subject. The stylesheet half is pinned in
 * `readerFooter.test.ts` (jsdom cannot see a pinned footer); this half pins
 * the DOM arrangement that makes the stylesheet's rules apply at all.
 */
describe("the reply verbs are a footer, not a header row", () => {
  it("comes AFTER the message body in the document", () => {
    renderPane();
    const verbs = screen.getByRole("group", { name: /responder/i });
    const body = document.querySelector("[class*='bodyRegion']");
    if (body === null) expect.fail("the reader rendered no body region");
    expect(
      body.compareDocumentPosition(verbs) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });

  it("is a SIBLING of the scrolling body, not inside it", () => {
    /*
     * The distinction the CSS depends on: a `flex: none` footer works only as
     * a child of the pane's column. Nested inside the scroller it would scroll
     * away with the message, which is the defect being fixed.
     */
    renderPane();
    const verbs = screen.getByRole("group", { name: /responder/i });
    expect(verbs.closest("[class*='bodyRegion']")).toBeNull();
  });

  it("is outside the header, where it used to be", () => {
    renderPane();
    const verbs = screen.getByRole("group", { name: /responder/i });
    expect(verbs.closest("header")).toBeNull();
  });

  it("keeps the verbs last in the tab order — the chrome still comes first", () => {
    /*
     * Moving the row from the header to the foot moves it in the tab order
     * too, and that is the CORRECT direction: the toolbar's verbs are reached
     * before the reply verbs, which is the order Gmail's reader has and the
     * order the eye reads the pane in.
     */
    renderPane();
    const bar = screen.getByRole("toolbar", { name: /más acciones/i });
    const verbs = screen.getByRole("group", { name: /responder/i });
    expect(
      bar.compareDocumentPosition(verbs) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });
});

/**
 * The swap: pinned pills, or an inline box in the flow — never both.
 *
 * Gmail's asymmetry, deliberately preserved. The PILLS are pinned; the BOX is
 * in the flow and scrolls with the content, because a pinned compose box would
 * eat half the reader and pin the thing you are writing over the thing you are
 * answering.
 */
describe("the pinned pills and the inline box swap places", () => {
  const BOX = <div data-testid="inline-box">a reply in progress</div>;

  it("the pinned row disappears entirely while the box exists", () => {
    renderPane({ inlineCompose: BOX });
    expect(screen.queryByRole("group", { name: /responder/i })).not.toBeInTheDocument();
  });

  it("the box goes INSIDE the scrolling body, so it scrolls with the mail", () => {
    renderPane({ inlineCompose: BOX });
    const box = screen.getByTestId("inline-box");
    expect(box.closest("[class*='bodyRegion']")).not.toBeNull();
  });

  it("the pinned row returns when the box is gone", () => {
    renderPane();
    expect(screen.getByRole("group", { name: /responder/i })).toBeInTheDocument();
    expect(screen.queryByTestId("inline-box")).not.toBeInTheDocument();
  });
});

/**
 * The pinned strip in CONVERSATION view.
 *
 * The pane renders it from the target `ConversationView` publishes, so it acts
 * on the thread's newest message while the reducer that found it stays where it
 * was. The single-message cases above cover the other mode; this covers the
 * wiring between the two components.
 */
describe("the pinned strip in conversation view", () => {
  const THREAD = { id: "t1", emailIds: ["m1"] };

  it("acts on the message the CONVERSATION published, not the route's", async () => {
    /*
     * The wiring this describe exists for. `ConversationView` publishes which
     * message is newest; the pane renders the strip from that and calls
     * `onReplyToMessage` with it — the per-message callbacks, not the
     * route-scoped `onReply`/`onForward` the single-message reader uses.
     *
     * With a one-message thread the two coincide in VALUE, which is fine: what
     * is asserted is which callback fires, and that is what would break if
     * someone wired the conversation strip to the wrong pair.
     */
    const user = userEvent.setup();
    const props = renderPane({ conversationView: true, thread: THREAD });
    const strip = await screen.findByRole("group", { name: /responder/i });

    await user.click(within(strip).getByRole("button", { name: /^responder$/i }));
    expect(props.onReplyToMessage).toHaveBeenCalledTimes(1);
    expect(props.onReply).not.toHaveBeenCalled();

    await user.click(within(strip).getByRole("button", { name: /^reenviar$/i }));
    expect(props.onForwardMessage).toHaveBeenCalledTimes(1);
    expect(props.onForward).not.toHaveBeenCalled();
  });

  it("keeps the strip OUTSIDE the scrolling body here too", async () => {
    /*
     * The whole point of moving the row out of `ConversationView`: inside the
     * scroller it could only be pinned with `position: sticky`, which pins
     * against the scrollport's padding edge and left a gap at the bottom for
     * the message to show through.
     */
    renderPane({ conversationView: true, thread: THREAD });
    const strip = await screen.findByRole("group", { name: /responder/i });
    expect(strip.closest("[class*='bodyRegion']")).toBeNull();
  });

  it("shows no strip while an inline box is open", async () => {
    renderPane({
      conversationView: true,
      thread: THREAD,
      inlineCompose: <div data-testid="inline-box">writing</div>,
    });
    await screen.findByTestId("inline-box");
    expect(screen.queryByRole("group", { name: /responder/i })).not.toBeInTheDocument();
  });
});

/*
 * M1 (contract §2.4/§3.7): the read-only retention phase.
 *
 * The mailbox can be read, searched and exported but can no longer send —
 * its credential was re-issued without SMTP. What the reader owes the user is
 * the REASON: a row of verbs that answer with an error teaches the same thing
 * one failed attempt later, after they have written the reply.
 */
describe("ReadingPane — read-only retention", () => {
  it("replaces the reply strip with the reason", async () => {
    renderPane({ readOnly: true });
    expect(
      await screen.findByText("Esta casilla está en modo de solo lectura"),
    ).toBeInTheDocument();
    expect(screen.queryByRole("group", { name: /responder/i })).not.toBeInTheDocument();
  });

  it("keeps the strip for an ordinary account, so the notice is attributable", async () => {
    renderPane({ readOnly: false });
    expect(await screen.findByRole("group", { name: /responder/i })).toBeInTheDocument();
    expect(
      screen.queryByText("Esta casilla está en modo de solo lectura"),
    ).not.toBeInTheDocument();
  });

  it("drops the per-message reply verbs in conversation view too", async () => {
    // The pinned strip is not the only way to reply: each message in a
    // conversation carries its own arrow and ⋮ menu, and every verb in that
    // group sends mail. Hiding only the strip would leave a working-looking
    // reply button on every row.
    renderPane({
      readOnly: true,
      conversationView: true,
      thread: { id: "t1", emailIds: ["m1"] },
    });
    expect(
      await screen.findByText("Esta casilla está en modo de solo lectura"),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^responder$/i })).not.toBeInTheDocument();
  });
});

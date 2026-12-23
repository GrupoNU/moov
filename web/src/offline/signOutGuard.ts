import type { OutboxItem } from "@muu/core/mail/outbox";
import type { OutboxStore } from "./outboxStore";

/**
 * The checkpoint in front of a deliberate sign-out when mail is still unsent
 * (security audit 2026-12-15, AUTH-6 / CONT-4).
 *
 * Signing out now deletes the offline database WHOLE (`wipe.ts`), and the
 * outbox lives in it. Keeping the outbox alone would leave plaintext messages
 * on a possibly shared device until the same account signed in again — the
 * very leak the wipe closes — so the queue goes too. What makes that
 * acceptable is that it never happens silently: a user with N unsent messages
 * is told so and chooses. Declining keeps them signed in, with the queue
 * intact, to send it once the connection is back.
 *
 * Every message in the queue counts, `failed` included: a failed item is still
 * a message the user wrote and has not delivered.
 *
 * Resolves `true` when sign-out should proceed.
 */
export async function confirmSignOutWithOutbox({
  outbox,
  known,
  ask,
}: {
  /** The store, read fresh: the rendered list can lag a just-queued item. */
  readonly outbox: Pick<OutboxStore, "list"> | undefined;
  /** The rendered copy, used when there is no store to read. */
  readonly known: readonly OutboxItem[];
  /** Shows the confirmation for `unsent` messages; resolves the answer. */
  readonly ask: (unsent: number) => Promise<boolean>;
}): Promise<boolean> {
  let items: readonly OutboxItem[] = known;
  if (outbox !== undefined) {
    try {
      items = await outbox.list();
    } catch {
      // The store never rejects by contract; if it did, the rendered copy is
      // the best evidence there is.
    }
  }
  if (items.length === 0) return true;
  return ask(items.length);
}

import type { OutboxItem } from "@muu/core/mail/outbox";
import { request, STORE_OUTBOX, withTransaction } from "./idb";

/**
 * The durable queue.
 *
 * Separate from the state machine above so the interesting logic stays pure.
 * Every method resolves rather than rejecting, per `idb.ts` — but note the
 * asymmetry that matters: a failed READ is a cache miss and harmless, while a
 * failed WRITE means a message the user pressed Send on was not persisted.
 * {@link OutboxStore.put} therefore reports its success as a boolean, and the
 * composer refuses to close on false rather than pretending the mail is queued.
 */
export class OutboxStore {
  constructor(
    private readonly db: IDBDatabase,
    private readonly accountId: string,
  ) {}

  /** Persists one item. Returns false when the write did not commit. */
  async put(item: OutboxItem): Promise<boolean> {
    const done = await withTransaction(this.db, [STORE_OUTBOX], "readwrite", async (tx) => {
      await request(tx.objectStore(STORE_OUTBOX).put(item));
      return true;
    });
    return done === true;
  }

  /** Removes an item — a successful send, or the user discarding it. */
  async remove(id: string): Promise<void> {
    await withTransaction(this.db, [STORE_OUTBOX], "readwrite", async (tx) => {
      await request(tx.objectStore(STORE_OUTBOX).delete(id));
    });
  }

  /** Everything queued for this account, oldest first. */
  async list(): Promise<readonly OutboxItem[]> {
    const rows = await withTransaction(this.db, [STORE_OUTBOX], "readonly", async (tx) =>
      (await request(tx.objectStore(STORE_OUTBOX).getAll())) as readonly OutboxItem[],
    );
    if (rows === undefined) return [];
    return rows
      .filter((row) => row.accountId === this.accountId)
      .sort((a, b) => a.queuedAt - b.queuedAt);
  }

  /**
   * Returns `sending` items to `queued` at startup.
   *
   * A tab closed mid-drain leaves an item marked `sending` with nothing sending
   * it, and that item would be skipped by every future drain — a message stuck
   * forever in a state that looks like progress. Reclaiming them on boot is the
   * cheap fix, and it is safe: the send either happened (in which case the item
   * was removed) or it did not.
   */
  async reclaimStuck(): Promise<readonly OutboxItem[]> {
    const items = await this.list();
    const stuck = items.filter((item) => item.state === "sending");
    for (const item of stuck) await this.put({ ...item, state: "queued" });
    return stuck;
  }
}

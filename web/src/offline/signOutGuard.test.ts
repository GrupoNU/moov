import { describe, expect, it, vi } from "vitest";

import type { OutboxItem } from "@muu/core/mail/outbox";
import { confirmSignOutWithOutbox } from "./signOutGuard";

/**
 * Sign-out erases the outbox with the rest of the offline database (AUTH-6),
 * and a message in the outbox is one the user pressed Send on and believes is
 * on its way. So a deliberate sign-out with anything unsent ASKS first, and
 * only an explicit yes discards it.
 */

const item = (id: string, state: OutboxItem["state"] = "queued"): OutboxItem =>
  ({ id, state }) as unknown as OutboxItem;

describe("confirmSignOutWithOutbox", () => {
  it("signs out without asking when nothing is unsent", async () => {
    const ask = vi.fn(() => Promise.resolve(false));
    await expect(
      confirmSignOutWithOutbox({ outbox: { list: () => Promise.resolve([]) }, known: [], ask }),
    ).resolves.toBe(true);
    expect(ask).not.toHaveBeenCalled();
  });

  it("asks with the number of unsent messages, failed ones included", async () => {
    const ask = vi.fn(() => Promise.resolve(true));
    const outbox = { list: () => Promise.resolve([item("1"), item("2", "failed")]) };
    await expect(confirmSignOutWithOutbox({ outbox, known: [], ask })).resolves.toBe(true);
    expect(ask).toHaveBeenCalledWith(2);
  });

  it("stays signed in when the user declines", async () => {
    const outbox = { list: () => Promise.resolve([item("1")]) };
    await expect(
      confirmSignOutWithOutbox({ outbox, known: [], ask: () => Promise.resolve(false) }),
    ).resolves.toBe(false);
  });

  it("reads the queue fresh rather than trusting the rendered copy", async () => {
    // The rendered list can lag a just-queued message; the store cannot.
    const ask = vi.fn(() => Promise.resolve(true));
    const outbox = { list: () => Promise.resolve([item("1"), item("2"), item("3")]) };
    await confirmSignOutWithOutbox({ outbox, known: [item("1")], ask });
    expect(ask).toHaveBeenCalledWith(3);
  });

  it("falls back to the rendered copy when there is no store", async () => {
    const ask = vi.fn(() => Promise.resolve(true));
    await confirmSignOutWithOutbox({ outbox: undefined, known: [item("1")], ask });
    expect(ask).toHaveBeenCalledWith(1);
  });
});

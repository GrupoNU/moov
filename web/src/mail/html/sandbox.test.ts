import { describe, expect, it } from "vitest";

import { MESSAGE_SANDBOX } from "./sandbox";

describe("the message sandbox", () => {
  it("grants neither allow-scripts nor allow-same-origin", () => {
    // The pair together voids the sandbox; each alone is still refused.
    expect(MESSAGE_SANDBOX).not.toContain("allow-scripts");
    expect(MESSAGE_SANDBOX).not.toContain("allow-same-origin");
  });

  it("grants nothing beyond escaping popups", () => {
    const grants = MESSAGE_SANDBOX.split(/\s+/).filter(Boolean).sort();
    expect(grants).toEqual([
      "allow-popups",
      "allow-popups-to-escape-sandbox",
    ]);
    // Explicitly not present: forms, modals, top navigation, downloads,
    // pointer lock, presentation — each a capability mail content must lack.
    for (const forbidden of [
      "allow-forms", "allow-modals", "allow-top-navigation",
      "allow-top-navigation-by-user-activation", "allow-downloads",
      "allow-pointer-lock", "allow-presentation", "allow-orientation-lock",
    ]) {
      expect(MESSAGE_SANDBOX).not.toContain(forbidden);
    }
  });
});

import { describe, expect, it, vi } from "vitest";

import { browserStorage } from "./browserStorage";

describe("browserStorage", () => {
  it("is the page's own localStorage", () => {
    expect(browserStorage()).toBe(globalThis.localStorage);
  });

  it("is undefined, not an exception, when the browser refuses access", () => {
    const access = vi.spyOn(globalThis, "localStorage", "get").mockImplementation(() => {
      throw new Error("SecurityError");
    });
    expect(browserStorage()).toBeUndefined();
    access.mockRestore();
  });
});

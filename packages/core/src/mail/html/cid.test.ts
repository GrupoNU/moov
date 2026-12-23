import { describe, expect, it } from "vitest";

import { normalizeCid } from "./cid";

describe("normalizeCid", () => {
  it("normalizes content-ids from either side of the match", () => {
    expect(normalizeCid("cid:part1@x")).toBe("part1@x");
    expect(normalizeCid("CID:<part1@x>")).toBe("part1@x");
    expect(normalizeCid(" <part1@x> ")).toBe("part1@x");
    expect(normalizeCid("cid:image001.png%40ABC")).toBe("image001.png@ABC");
    // Case preserved: the fallback fold is the parent's decision.
    expect(normalizeCid("cid:Part1@X")).toBe("Part1@X");
  });
});

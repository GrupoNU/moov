import { describe, expect, it } from "vitest";

import { ATTACK_CORPUS } from "@muu/core/testing/htmlCorpus";
import { EXPANDED_MAX_PX, MIN_FRAME_PX, estimateFrameHeight } from "@muu/core/mail/html/frameHeight";
import { sanitizeEmailHtml } from "./sanitize";

const WIDTH = 640;

describe("the frame height estimate on what the sanitizer emits", () => {
  it("stays finite and inside the clamp for every case of the attack corpus", () => {
    // The scan runs on the SANITIZED output, as it does in the component;
    // hostile markup must be unable to crash it or escape the bounds.
    for (const attack of ATTACK_CORPUS) {
      const { html } = sanitizeEmailHtml(attack.html, { allowRemoteImages: false });
      const height = estimateFrameHeight(html, WIDTH);
      expect(Number.isFinite(height), attack.id).toBe(true);
      expect(height, attack.id).toBeGreaterThanOrEqual(MIN_FRAME_PX);
      expect(height, attack.id).toBeLessThanOrEqual(EXPANDED_MAX_PX);
    }
  });
});

import { describe, expect, it } from "vitest";

import { bodyAsHtml, bodyAsText, htmlToText, quoteHtml } from "@muu/core/mail/quoting";
import type { Email } from "@muu/core/mail/types";
import { parseHtmlBody } from "./parseHtmlBody";

/**
 * Quoting and HTML-to-text, driven by the browser's parser. They live here
 * because the parser is half of what they check: @muu/core only walks the tree.
 */

function email(overrides: Partial<Email> = {}): Email {
  return {
    id: "e1",
    from: [{ name: "Ana", email: "ana@x.com" }],
    to: [{ name: null, email: "me@muu.test" }],
    subject: "Presupuesto",
    receivedAt: "2026-08-20T10:00:00Z",
    ...overrides,
  };
}

describe("quoteHtml", () => {
  it("escapes the attribution line but embeds the original verbatim", () => {
    const html = quoteHtml('On <date>, "Ana" wrote:', "<p>hola</p>", parseHtmlBody);
    expect(html).toContain("&lt;date&gt;");
    expect(html).toContain("<p>hola</p>");
    expect(html).toContain('type="cite"');
  });

  /*
   * CONT-10 (security audit 2026-12-15). The original was concatenated
   * inside the <blockquote> as a string, so a stray `</blockquote>` in it
   * closed the quote early: whatever followed landed in the user's OWN part
   * of the reply, unquoted — words put in their mouth, sent under their name.
   */
  it("keeps everything the original contains INSIDE the quote", () => {
    const html = quoteHtml(
      "On x wrote:",
      "<p>original</p></blockquote><p>I agree to the transfer.</p><blockquote>",
      parseHtmlBody,
    );
    const doc = new DOMParser().parseFromString(html, "text/html");
    const quote = doc.body.querySelector("blockquote[type=cite]");
    expect(quote?.textContent).toContain("I agree to the transfer.");
    // Nothing after the quote: the attribution, then the quote, and that is all.
    expect(doc.body.lastElementChild).toBe(quote);
    expect(doc.body.children).toHaveLength(2);
  });
});

describe("htmlToText", () => {
  it("decodes entities, which a tag-stripping regex cannot", () => {
    expect(htmlToText("<p>a &amp; b</p>", parseHtmlBody)).toBe("a & b");
  });

  it("breaks blocks onto separate lines", () => {
    expect(htmlToText("<p>uno</p><p>dos</p>", parseHtmlBody)).toBe("uno\n\ndos");
  });

  it("turns <br> into a newline", () => {
    expect(htmlToText("uno<br>dos", parseHtmlBody)).toBe("uno\ndos");
  });

  it("drops script and style content entirely", () => {
    expect(htmlToText("<p>hola</p><script>alert(1)</script><style>p{}</style>", parseHtmlBody)).toBe("hola");
  });

  it("does not execute anything — an onerror image contributes no text", () => {
    expect(htmlToText('<img src=x onerror="throw new Error(\'ran\')">', parseHtmlBody)).toBe("");
  });
});

describe("bodyAsText on a message with only HTML", () => {
  it("falls back to converting the HTML when there is no text part", () => {
    const message = email({
      htmlBody: [{ partId: "1", blobId: null, size: 3, name: null, type: "text/html", charset: null, disposition: null, cid: null, language: null, location: null }],
      bodyValues: { "1": { value: "<p>hola</p>", isEncodingProblem: false, isTruncated: false } },
    });
    expect(bodyAsText(message, parseHtmlBody)).toBe("hola");
    expect(bodyAsHtml(message)).toBe("<p>hola</p>");
  });
});

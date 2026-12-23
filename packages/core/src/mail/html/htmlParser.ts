/**
 * An HTML parser, supplied by the client.
 *
 * Quoting a message and reducing one to text both need a real tree: a regular
 * expression leaves entities undecoded and a stray `</blockquote>` able to end
 * the quote early. The web passes the browser's own parser
 * (web/src/mail/html/parseHtmlBody.ts), whose nodes already have this shape; a
 * client without a DOM adapts an HTML5 parser such as parse5.
 *
 * Whatever is passed MUST be inert: no script runs and nothing loads while it
 * parses. The input is a message someone else wrote.
 */
export type HtmlParser = (html: string) => HtmlBody;

/** The part of a DOM node this package reads. */
export interface HtmlNode {
  /** 1 for an element, 3 for text; anything else is skipped. */
  readonly nodeType: number;
  /** Set on elements, in any case. */
  readonly tagName?: string;
  readonly textContent: string | null;
  readonly childNodes: ArrayLike<HtmlNode>;
}

/** The `<body>` of the parsed document. */
export interface HtmlBody extends HtmlNode {
  /** The body's markup serialized back: balanced, whatever came in. */
  readonly innerHTML: string;
}

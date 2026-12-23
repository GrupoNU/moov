/**
 * The browser's HTML parser, for the parts of @muu/core that need a tree.
 *
 * A `DOMParser` document is inert: no script runs, no handler fires and no
 * image loads in one.
 */
export function parseHtmlBody(html: string): HTMLElement {
  return new DOMParser().parseFromString(html, "text/html").body;
}

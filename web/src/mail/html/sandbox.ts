/** The sandbox grants for the message iframe, exported so a test can pin
 * them: popups so a link can open its new tab, escaping the sandbox so the
 * OPENED page runs normally (it is someone's real site, not mail content).
 * Absent and load-bearing: allow-scripts, allow-same-origin,
 * allow-top-navigation, allow-forms, allow-modals, allow-downloads. */
export const MESSAGE_SANDBOX = "allow-popups allow-popups-to-escape-sandbox";

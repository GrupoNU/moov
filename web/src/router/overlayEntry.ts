import { useEffect, useRef } from "react";

/**
 * History entries that stand for something open OVER a page.
 *
 * On a phone, Back is how a panel is dismissed. An open panel therefore gets a
 * history entry of its own, with the page's URL and this mark in its state:
 * Back pops it and the panel closes, with the page untouched.
 *
 * The entry must not outlive the panel, or Back would do nothing once for
 * every time a menu was opened. There are two ways it goes: the router puts a
 * destination chosen from the panel in its place (`RouterProvider.navigate`),
 * and `useBackToClose` pops it when the panel closes without going anywhere.
 */
const OVERLAY_STATE = { muuOverlay: true };

/** True when the current history entry belongs to an open panel. */
export function isOverlayEntry(): boolean {
  const state: unknown = window.history.state;
  return typeof state === "object" && state !== null && "muuOverlay" in state;
}

/** While `isOpen`, the browser's Back button calls `onClose`. */
export function useBackToClose(isOpen: boolean, onClose: () => void): void {
  const onCloseRef = useRef(onClose);
  useEffect(() => {
    onCloseRef.current = onClose;
  }, [onClose]);

  useEffect(() => {
    if (!isOpen) return undefined;
    // Already marked after a reload with the panel open: reuse that entry.
    if (!isOverlayEntry()) window.history.pushState(OVERLAY_STATE, "");
    const onPopState = (): void => {
      onCloseRef.current();
    };
    window.addEventListener("popstate", onPopState);
    return () => {
      window.removeEventListener("popstate", onPopState);
      if (isOverlayEntry()) window.history.back();
    };
  }, [isOpen]);
}

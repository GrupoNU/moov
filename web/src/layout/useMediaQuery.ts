import { useCallback, useSyncExternalStore } from "react";

/**
 * The width below which there is no room for the rail beside the list.
 *
 * The stylesheets carry the same condition as a literal (a media query cannot
 * read a variable); `phoneShell.test.ts` holds the two together. It is a width
 * and not a device: a desktop window dragged this narrow needs the same way to
 * reach its folders.
 */
export const PHONE_MEDIA = "(max-width: 860px)";

/** Too narrow for every verb of a toolbar at a finger's size; some go to its menu. */
export const NARROW_MEDIA = "(max-width: 480px)";

/** The composer fills the screen (`Composer.module.css`). */
export const COMPOSER_FILLS_MEDIA = "(max-width: 640px)";

/** The main pointer is a finger. Not a width: a tablet is wide, a window can be narrow. */
export const TOUCH_MEDIA = "(pointer: coarse)";

/** Whether `query` matches, kept current as the window changes. */
export function useMediaQuery(query: string): boolean {
  const subscribe = useCallback(
    (onChange: () => void) => {
      const list = window.matchMedia(query);
      list.addEventListener("change", onChange);
      return () => {
        list.removeEventListener("change", onChange);
      };
    },
    [query],
  );
  return useSyncExternalStore(subscribe, () => window.matchMedia(query).matches);
}

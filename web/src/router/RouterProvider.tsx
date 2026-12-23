import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";

import { isOverlayEntry } from "./overlayEntry";
import {
  formatRoute,
  openMessageId,
  parseRoute,
  routesEqual,
  withMessage,
  type Route,
} from "./routes";

/**
 * The router: a subscription to the History API, and nothing more.
 *
 * `useSyncExternalStore` is deliberately NOT used here even though the browser
 * history is an external store. Its `getSnapshot` must return a referentially
 * stable value, and a parsed Route is a fresh object on every call — the
 * standard fix (memoising by URL string) reimplements the state this component
 * already holds. A `popstate` listener writing state is the same thing with
 * less ceremony.
 */

export interface RouterValue {
  readonly route: Route;
  /** Pushes a new entry: the user chose to go somewhere, and Back must return. */
  readonly navigate: (route: Route) => void;
  /**
   * Replaces the current entry: the app is correcting the URL to match state
   * the user did not choose (a role alias resolving to an id, a search whose
   * text changed by one keystroke). Pushing these would make Back require one
   * press per character typed.
   */
  readonly replace: (route: Route) => void;
  /**
   * Leaves the open message for its list, taking back the history entries that
   * opening it added: Back then goes where the person was before the message,
   * not into it again. A message reached by a link has no list behind it, and
   * its entry becomes the list's.
   */
  readonly closeMessage: () => void;
  readonly back: () => void;
}

/**
 * How many entries back the list is, kept in a message's own history entry so
 * that a reload or the browser's Back cannot lose count.
 */
function stepsState(steps: number | undefined): { readonly muuSteps: number } | null {
  return steps === undefined ? null : { muuSteps: steps };
}

function readSteps(): number | undefined {
  const state: unknown = window.history.state;
  if (typeof state !== "object" || state === null || !("muuSteps" in state)) return undefined;
  return typeof state.muuSteps === "number" ? state.muuSteps : undefined;
}

/** The count for `next`, or `undefined` when its list is not behind it. */
function stepsTo(current: Route, next: Route, steps: number | undefined): number | undefined {
  if (openMessageId(next) === undefined) return undefined;
  if (!routesEqual(withMessage(current, undefined), withMessage(next, undefined))) return undefined;
  if (openMessageId(current) === undefined) return 1;
  return steps === undefined ? undefined : steps + 1;
}

const RouterContext = createContext<RouterValue | undefined>(undefined);

export interface RouterProviderProps {
  readonly children: ReactNode;
  /** Tests supply an initial URL instead of touching window.history. */
  readonly initialUrl?: string;
}

export function RouterProvider({
  children,
  initialUrl,
}: RouterProviderProps): React.JSX.Element {
  const [route, setRoute] = useState<Route>(() =>
    parseRoute(
      initialUrl ??
        (typeof window === "undefined"
          ? "/"
          : `${window.location.pathname}${window.location.search}`),
    ),
  );

  /**
   * The route as of NOW, for the functions below. They act on the history
   * immediately, so two calls in one handler must each see the other's result;
   * a `setState` updater would run later, and twice in development.
   */
  const routeRef = useRef(route);
  const show = useCallback((next: Route): void => {
    routeRef.current = next;
    setRoute(next);
  }, []);

  /** A `history.go` still on its way; what was navigated to meanwhile waits. */
  const isTraversing = useRef(false);
  const waiting = useRef<Route | undefined>(undefined);

  // Back and forward. Without this listener the URL changes and the app does
  // not — the single most common way a hand-rolled router is broken.
  useEffect(() => {
    if (typeof window === "undefined") return undefined;
    const onPopState = (): void => {
      isTraversing.current = false;
      const landed = parseRoute(`${window.location.pathname}${window.location.search}`);
      const next = waiting.current;
      waiting.current = undefined;
      if (next !== undefined && !routesEqual(landed, next)) {
        window.history.pushState(stepsState(stepsTo(landed, next, undefined)), "", formatRoute(next));
        return;
      }
      // Popping a panel's entry (`overlayEntry.ts`) lands on the same page.
      if (!routesEqual(routeRef.current, landed)) show(landed);
    };
    window.addEventListener("popstate", onPopState);
    return () => {
      window.removeEventListener("popstate", onPopState);
    };
  }, [show]);

  const navigate = useCallback(
    (next: Route): void => {
      const current = routeRef.current;
      // Navigating to where you already are must not add a history entry;
      // otherwise clicking the open message five times means five Backs.
      if (routesEqual(current, next)) return;
      show(next);
      if (isTraversing.current) {
        waiting.current = next;
        return;
      }
      const state = stepsState(stepsTo(current, next, readSteps()));
      // Chosen from an open panel: the destination takes the panel's entry, so
      // Back returns to the page and not to a panel that is gone.
      if (isOverlayEntry()) window.history.replaceState(state, "", formatRoute(next));
      else window.history.pushState(state, "", formatRoute(next));
    },
    [show],
  );

  const replace = useCallback(
    (next: Route): void => {
      if (routesEqual(routeRef.current, next)) return;
      show(next);
      // The entry is the same place under a better name, so it keeps its state.
      window.history.replaceState(window.history.state, "", formatRoute(next));
    },
    [show],
  );

  const closeMessage = useCallback((): void => {
    const current = routeRef.current;
    if (openMessageId(current) === undefined) return;
    const list = withMessage(current, undefined);
    const steps = readSteps();
    // Painted now; the history follows a moment later.
    show(list);
    if (steps === undefined) {
      window.history.replaceState(null, "", formatRoute(list));
    } else {
      isTraversing.current = true;
      window.history.go(-steps);
    }
  }, [show]);

  const back = useCallback((): void => {
    if (typeof window !== "undefined") window.history.back();
  }, []);

  const value = useMemo<RouterValue>(
    () => ({ route, navigate, replace, closeMessage, back }),
    [route, navigate, replace, closeMessage, back],
  );

  return <RouterContext.Provider value={value}>{children}</RouterContext.Provider>;
}

export function useRouter(): RouterValue {
  const context = useContext(RouterContext);
  if (context === undefined) {
    throw new Error("useRouter must be used inside a <RouterProvider>");
  }
  return context;
}

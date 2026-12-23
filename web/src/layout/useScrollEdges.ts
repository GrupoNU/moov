import { useCallback, useEffect, useLayoutEffect, useState, type RefObject } from "react";

/** What a sideways scroller is hiding, at each end. */
export interface ScrollEdges {
  readonly start: boolean;
  readonly end: boolean;
}

/**
 * Watches a horizontal scroller, so its owner can SAY that there is more.
 * A finger gets no scrollbar until it has already scrolled.
 */
export function useScrollEdges(ref: RefObject<HTMLElement | null>): {
  readonly edges: ScrollEdges;
  readonly onScroll: () => void;
} {
  const [edges, setEdges] = useState<ScrollEdges>({ start: false, end: false });
  const measure = useCallback((): void => {
    const element = ref.current;
    if (element === null) return;
    // One pixel of slack: scrolled to the end is often a fraction short of it.
    const start = element.scrollLeft > 1;
    const end = element.scrollLeft + element.clientWidth < element.scrollWidth - 1;
    setEdges((now) => (now.start === start && now.end === end ? now : { start, end }));
  }, [ref]);

  // Every render: the tabs inside may have changed without the row resizing.
  useLayoutEffect(measure);

  useEffect(() => {
    const element = ref.current;
    if (element === null || typeof ResizeObserver === "undefined") return undefined;
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    return () => {
      observer.disconnect();
    };
  }, [measure, ref]);

  return { edges, onScroll: measure };
}

import { act, fireEvent, render, screen } from "@testing-library/react";
import { useRef } from "react";
import { describe, expect, it } from "vitest";

import { useScrollEdges } from "./useScrollEdges";

function Row(): React.JSX.Element {
  const ref = useRef<HTMLDivElement | null>(null);
  const { edges, onScroll } = useScrollEdges(ref);
  return (
    <>
      <div
        data-testid="row"
        // jsdom lays nothing out, so the sizes are given.
        ref={(node) => {
          ref.current = node;
          if (node === null) return;
          Object.defineProperty(node, "clientWidth", { configurable: true, value: 300 });
          Object.defineProperty(node, "scrollWidth", { configurable: true, value: 500 });
        }}
        onScroll={onScroll}
      />
      <output>{`${edges.start ? "<" : ""}${edges.end ? ">" : ""}`}</output>
    </>
  );
}

describe("useScrollEdges", () => {
  it("says which ends hide something, as the row moves", () => {
    render(<Row />);
    const row = screen.getByTestId("row");
    const to = (left: number): string | null => {
      act(() => {
        row.scrollLeft = left;
        fireEvent.scroll(row);
      });
      return screen.getByRole("status").textContent;
    };
    expect(screen.getByRole("status").textContent).toBe(">");
    expect(to(100)).toBe("<>");
    expect(to(200)).toBe("<");
  });
});

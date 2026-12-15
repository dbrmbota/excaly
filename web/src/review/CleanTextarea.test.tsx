import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { CleanTextarea } from "@/review/CleanTextarea";

describe("CleanTextarea", () => {
  it("hides native corner resizer and supports vertical edge dragging", () => {
    render(<CleanTextarea data-testid="clean-ta" rows={3} />);
    const textarea = screen.getByTestId("clean-ta") as HTMLTextAreaElement;
    expect(textarea).toHaveClass("resize-none");

    const edge = screen.getByTestId("textarea-resize-edge");
    fireEvent.pointerDown(edge, { button: 0, clientY: 100 });
    fireEvent.pointerMove(window, { clientY: 160 });
    fireEvent.pointerUp(window);

    expect(textarea.style.height).toBe("132px");
  });
});

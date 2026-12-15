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

  it("wraps text inside a flush, overflow-hidden rounded wrapper", () => {
    render(<CleanTextarea data-testid="clean-ta" rows={3} />);
    const wrapper = screen.getByTestId("textarea-wrapper");
    const textarea = screen.getByTestId("clean-ta") as HTMLTextAreaElement;

    expect(wrapper).toHaveClass(
      "overflow-hidden",
      "rounded-[var(--border-radius-lg)]",
      "border",
    );
    expect(wrapper.className).not.toMatch(/(?:^|\s)p[trblxy]?-/);
    expect(textarea).toHaveClass(
      "whitespace-pre-wrap",
      "wrap-anywhere",
      "overflow-x-hidden",
      "overflow-y-auto",
      "rounded-none",
      "border-0",
      "bg-transparent",
      "p-3",
    );
    expect(textarea).toHaveAttribute("wrap", "soft");
  });

  it("supports compact variant styling", () => {
    render(<CleanTextarea data-testid="clean-ta" variant="compact" rows={5} />);
    const wrapper = screen.getByTestId("textarea-wrapper");
    const textarea = screen.getByTestId("clean-ta");

    expect(wrapper).toHaveClass("rounded-[var(--border-radius-md)]");
    expect(textarea).toHaveClass("p-2", "font-mono", "text-xs");
  });
});

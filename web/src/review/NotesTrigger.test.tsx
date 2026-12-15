import { act, fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { NOTES_SIDEBAR_NAME } from "@/review/canvas";
import { NotesTrigger } from "@/review/NotesTrigger";
import { createReviewStore } from "@/review/store";

describe("NotesTrigger", () => {
  it("shows loading label before first snapshot, live count once ready, and open tint", () => {
    const store = createReviewStore();
    const onToggle = vi.fn();

    const { rerender } = render(
      <NotesTrigger
        store={store}
        appState={{ openSidebar: null }}
        onToggle={onToggle}
      />,
    );

    const button = screen.getByTestId("notes-trigger");
    expect(button).toHaveTextContent("Notes");
    expect(button).not.toHaveTextContent("(0)");
    expect(button).toHaveAttribute("aria-expanded", "false");
    expect(button).not.toHaveClass("active");

    act(() => {
      store.onOpen();
      store.onNotes(
        JSON.stringify({
          notes: [
            {
              id: "n1",
              elementIds: ["r1"],
              body: "Check label",
              createdAt: "2026-01-01T00:00:00Z",
            },
            {
              id: "n2",
              elementIds: ["r2"],
              body: "Move box",
              createdAt: "2026-01-01T00:01:00Z",
            },
          ],
        }),
      );
    });
    expect(button).toHaveTextContent("Notes (2)");

    fireEvent.click(button);
    expect(onToggle).toHaveBeenCalledTimes(1);

    rerender(
      <NotesTrigger
        store={store}
        appState={{ openSidebar: { name: NOTES_SIDEBAR_NAME } }}
        onToggle={onToggle}
      />,
    );
    expect(button).toHaveAttribute("aria-expanded", "true");
    expect(button).toHaveClass("active");

    rerender(
      <NotesTrigger
        store={store}
        appState={{ openSidebar: null }}
        isMobile
        onToggle={onToggle}
      />,
    );
    const mobileButton = screen.getByTestId("notes-trigger");
    expect(mobileButton.textContent).toBe("");
    expect(mobileButton).toHaveAttribute("aria-label", "Notes (2)");
    expect(mobileButton).toHaveAttribute(
      "title",
      "Notes (2) — press N on canvas to add a note",
    );
    expect(mobileButton).toHaveAttribute(
      "aria-description",
      "Press N on the canvas with elements selected to add a note",
    );
  });
});

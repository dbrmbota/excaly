import type { Device } from "@excalidraw/excalidraw/types";
import { act, fireEvent, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";
import type { ReviewCanvasAdapter } from "@/review/canvas";
import { ReviewSidebar } from "@/review/ReviewSidebar";
import { createReviewStore } from "@/review/store";
import type { ReviewApi } from "@/review/types";

const deviceState = vi.hoisted(() => ({
  current: {
    viewport: { isMobile: false, isLandscape: false },
    editor: { isMobile: false, canFitSidebar: true },
    isTouchScreen: false,
  } as Device,
}));

vi.mock("@excalidraw/excalidraw", () => {
  const React = require("react");
  const HeaderCtx = React.createContext({
    docked: false,
    onDock: undefined as ((d: boolean) => void) | undefined,
  });
  const Sidebar = Object.assign(
    ({
      name,
      docked,
      onDock,
      children,
    }: {
      name: string;
      docked?: boolean;
      onDock?: (d: boolean) => void;
      children: ReactNode;
    }) =>
      React.createElement(
        HeaderCtx.Provider,
        { value: { docked: Boolean(docked), onDock } },
        React.createElement(
          "aside",
          {
            "data-testid": `sidebar-${name}`,
            "data-docked": String(Boolean(docked)),
          },
          children,
        ),
      ),
    {
      Header: ({ children }: { children?: ReactNode }) => {
        const { docked, onDock } = React.useContext(HeaderCtx);
        return React.createElement(
          "div",
          { "data-testid": "sidebar-header" },
          children,
          deviceState.current.editor.canFitSidebar && onDock
            ? React.createElement(
                "button",
                {
                  type: "button",
                  "data-testid": "sidebar-dock",
                  onClick: () => onDock(!docked),
                },
                "Dock",
              )
            : null,
        );
      },
    },
  );
  return {
    Sidebar,
    useDevice: () => deviceState.current,
  };
});

describe("ReviewSidebar", () => {
  it("renders loading, error without data, stale warning with preserved notes, plain text, and empty state", () => {
    deviceState.current = {
      viewport: { isMobile: false, isLandscape: false },
      editor: { isMobile: false, canFitSidebar: true },
      isTouchScreen: false,
    };
    const store = createReviewStore();
    render(<ReviewSidebar store={store} />);

    expect(screen.getByTestId("sidebar-excaly-notes")).toHaveAttribute(
      "data-docked",
      "true",
    );
    expect(screen.getByTestId("notes-loading")).toBeInTheDocument();
    expect(screen.queryByTestId("notes-empty")).not.toBeInTheDocument();

    act(() => {
      store.onError({ closed: false });
    });
    expect(screen.getByTestId("notes-error")).toBeInTheDocument();
    expect(screen.queryByTestId("notes-empty")).not.toBeInTheDocument();

    act(() => {
      store.onOpen();
      store.onNotes(
        JSON.stringify({
          notes: [
            {
              id: "n1",
              elementIds: ["el-1", "el-2"],
              body: "<script>alert(1)</script> line1\nline2",
              createdAt: "2026-01-01T00:00:00Z",
            },
          ],
        }),
      );
    });
    expect(screen.getByTestId("notes-sidebar-count")).toHaveTextContent("1");
    expect(screen.getByTestId("note-card")).toHaveTextContent(
      "<script>alert(1)</script>",
    );
    expect(screen.getByTestId("note-card").querySelector("script")).toBeNull();

    act(() => {
      store.onNotes(JSON.stringify({ error: "notes unavailable" }));
    });
    expect(screen.getByTestId("notes-stale-banner")).toHaveTextContent(
      "notes unavailable",
    );
    expect(screen.getByTestId("note-card")).toBeInTheDocument();

    act(() => {
      store.onNotes(JSON.stringify({ notes: [] }));
    });
    expect(screen.queryByTestId("notes-stale-banner")).not.toBeInTheDocument();
    expect(screen.getByTestId("notes-empty")).toBeInTheDocument();

    fireEvent.click(screen.getByTestId("sidebar-dock"));
    expect(screen.getByTestId("sidebar-excaly-notes")).toHaveAttribute(
      "data-docked",
      "false",
    );
  });

  it("forces overlay mode when desktop cannot fit sidebar or on mobile", () => {
    const store = createReviewStore();
    deviceState.current = {
      viewport: { isMobile: false, isLandscape: false },
      editor: { isMobile: false, canFitSidebar: false },
      isTouchScreen: false,
    };
    const { rerender } = render(<ReviewSidebar store={store} />);
    expect(screen.getByTestId("sidebar-excaly-notes")).toHaveAttribute(
      "data-docked",
      "false",
    );
    expect(screen.queryByTestId("sidebar-dock")).not.toBeInTheDocument();

    deviceState.current = {
      viewport: { isMobile: true, isLandscape: false },
      editor: { isMobile: true, canFitSidebar: false },
      isTouchScreen: true,
    };
    rerender(<ReviewSidebar store={store} />);
    expect(screen.getByTestId("sidebar-excaly-notes")).toHaveAttribute(
      "data-docked",
      "false",
    );
  });

  it("renders live labels, duplicate IDs, explicit missing chips, active styling, and partial/missing focus feedback", () => {
    deviceState.current = {
      viewport: { isMobile: false, isLandscape: false },
      editor: { isMobile: false, canFitSidebar: true },
      isTouchScreen: false,
    };
    const setNotesOpen = vi.fn();
    const describe = vi.fn<ReviewCanvasAdapter["describe"]>(() => {
      return new Map([
        ["r1", { type: "rectangle", label: "Auth" }],
        ["r2", { type: "rectangle", label: "Auth" }],
        ["f1", { type: "frame", label: "Flow" }],
        ["r3", { type: "rectangle" }],
      ]);
    });
    const focus = vi.fn<ReviewCanvasAdapter["focus"]>((ids) => {
      if (ids[0] === "missing-only") {
        return { focused: [], missing: ["missing-only"] };
      }
      return { focused: ["r1", "r2"], missing: ["gone-1"] };
    });
    const store = createReviewStore({
      canvas: {
        describe,
        focus,
        setNotesOpen,
        selectedIds: () => [],
        showSelectionHint: vi.fn(),
      },
    });

    const { rerender } = render(<ReviewSidebar store={store} />);
    act(() => {
      store.onOpen();
      store.onNotes(
        JSON.stringify({
          notes: [
            {
              id: "n1",
              elementIds: ["r1", "r2", "f1", "r3", "gone-1"],
              body: "Check targets",
              createdAt: "2026-01-01T00:00:00Z",
            },
            {
              id: "n2",
              elementIds: ["missing-only"],
              body: "Orphaned",
              createdAt: "2026-01-01T00:01:00Z",
            },
            {
              id: "n3",
              elementIds: ["r3", "gone-1"],
              body: "Unlabeled and missing",
              createdAt: "2026-01-01T00:02:00Z",
            },
          ],
        }),
      );
    });

    const chips = screen.getAllByTestId("note-target-chip");
    expect(chips[0]).toHaveTextContent("Auth (r1)");
    expect(chips[1]).toHaveTextContent("Auth (r2)");
    expect(chips[2]).toHaveTextContent("Flow (f1)");
    expect(screen.getByTestId("note-target-more")).toHaveTextContent(
      "and 2 more (r3, gone-1)",
    );
    expect(chips[3]).toHaveAttribute("data-missing", "true");
    expect(chips[3]).toHaveTextContent("Missing · missing-only");
    expect(chips[4]).toHaveTextContent("rectangle · r3");
    expect(chips[5]).toHaveAttribute("data-missing", "true");
    expect(chips[5]).toHaveTextContent("Missing · gone-1");

    const focusButtons = screen.getAllByTestId("note-focus-button");
    expect(focusButtons[0].className).toContain("focus-visible:outline-2");

    fireEvent.click(focusButtons[0]);
    const cards = screen.getAllByTestId("note-card");
    expect(cards[0]).toHaveAttribute("data-active", "true");
    expect(cards[0].className).toContain(
      "bg-[var(--color-surface-primary-container)]",
    );
    expect(cards[0].className).toContain(
      "text-[var(--color-on-primary-container)]",
    );
    expect(screen.getByTestId("note-active-indicator")).toHaveTextContent(
      "In view",
    );
    expect(cards[0].className).toContain(
      "border-[var(--color-surface-primary-container)]",
    );
    expect(cards[1].className).toContain(
      "border-[var(--color-border-outline-variant)]",
    );
    expect(chips[0].className).toContain(
      "border-[var(--color-border-outline-variant)]",
    );
    expect(screen.getByTestId("notes-focus-notice")).toHaveTextContent(
      "Focused 2 of 3 targets (1 missing: gone-1).",
    );
    expect(screen.getByTestId("notes-focus-announcement")).toHaveTextContent(
      "Focused 2 of 3 targets (1 missing: gone-1).",
    );
    expect(setNotesOpen).not.toHaveBeenCalled();

    // Unpin to half-screen/desktop overlay and focus -> keeps sidebar open.
    fireEvent.click(screen.getByTestId("sidebar-dock"));
    fireEvent.click(focusButtons[0]);
    expect(setNotesOpen).not.toHaveBeenCalled();

    // Switch to mobile overlay: zero survivors stay open, surviving focus closes overlay.
    deviceState.current = {
      viewport: { isMobile: true, isLandscape: false },
      editor: { isMobile: true, canFitSidebar: false },
      isTouchScreen: true,
    };
    rerender(<ReviewSidebar store={store} />);
    fireEvent.click(screen.getAllByTestId("note-focus-button")[1]);
    expect(screen.getByTestId("notes-focus-notice")).toHaveAttribute(
      "data-kind",
      "missing",
    );
    expect(setNotesOpen).not.toHaveBeenCalled();

    fireEvent.click(screen.getAllByTestId("note-focus-button")[0]);
    expect(setNotesOpen).toHaveBeenCalledWith(false);
  });

  it("renders separate delete button with inline confirmation, external-removal dismissal, and explicit refresh recovery", async () => {
    deviceState.current = {
      viewport: { isMobile: false, isLandscape: false },
      editor: { isMobile: false, canFitSidebar: true },
      isTouchScreen: false,
    };
    let resolveDelete!: () => void;
    const remove = vi.fn(
      () =>
        new Promise<void>((res) => {
          resolveDelete = res;
        }),
    );
    const refresh = vi.fn(async () => []);
    const store = createReviewStore({ api: { remove, refresh } });

    const { unmount } = render(<ReviewSidebar store={store} />);
    act(() => {
      store.onOpen();
      store.onNotes(
        JSON.stringify({
          notes: [
            {
              id: "n1",
              elementIds: ["r1"],
              body: "First note",
              createdAt: "2026-01-01T00:00:00Z",
            },
            {
              id: "n2",
              elementIds: ["r2"],
              body: "Second note",
              createdAt: "2026-01-01T00:01:00Z",
            },
          ],
        }),
      );
    });

    // Focus and delete buttons are siblings, never nested.
    const focusBtns = screen.getAllByTestId("note-focus-button");
    const deleteBtns = screen.getAllByTestId("note-delete-button");
    expect(focusBtns[0].contains(deleteBtns[0])).toBe(false);

    // Inline confirmation opens on click and dismisses when note disappears externally.
    fireEvent.click(deleteBtns[0]);
    expect(screen.getByTestId("note-delete-confirm-panel")).toBeInTheDocument();
    act(() => {
      store.onNotes(
        JSON.stringify({
          notes: [
            {
              id: "n2",
              elementIds: ["r2"],
              body: "Second note",
              createdAt: "2026-01-01T00:01:00Z",
            },
          ],
        }),
      );
    });
    expect(
      screen.queryByTestId("note-delete-confirm-panel"),
    ).not.toBeInTheDocument();

    // Confirm delete for n2 -> pending -> 204 -> Updating notes + Refresh notes -> refresh clears.
    fireEvent.click(screen.getByTestId("note-delete-button"));
    fireEvent.click(screen.getByTestId("note-delete-confirm"));
    expect(remove).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId("note-delete-button")).toHaveAttribute(
      "aria-label",
      "Deleting note...",
    );

    await act(async () => {
      resolveDelete();
    });
    expect(screen.getByTestId("notes-updating-banner")).toHaveTextContent(
      "Updating notes...",
    );
    await act(async () => {
      fireEvent.click(screen.getByTestId("notes-refresh-button"));
    });
    expect(refresh).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId("notes-empty")).toBeInTheDocument();

    // Confirmation clears on sidebar dismissal/unmount.
    act(() => {
      store.onNotes(
        JSON.stringify({
          notes: [
            {
              id: "n3",
              elementIds: ["r1"],
              body: "Third note",
              createdAt: "2026-01-01T00:02:00Z",
            },
          ],
        }),
      );
    });
    fireEvent.click(screen.getByTestId("note-delete-button"));
    expect(store.getSnapshot().confirmingDeleteId).toBe("n3");
    unmount();
    expect(store.getSnapshot().confirmingDeleteId).toBeNull();
  });

  it("supports Add Note with N keycap, focuses composer, preserves draft across Back/Library switch, and supports Save anyway", async () => {
    deviceState.current = {
      viewport: { isMobile: false, isLandscape: false },
      editor: { isMobile: false, canFitSidebar: true },
      isTouchScreen: false,
    };
    let selected: string[] = [];
    const liveIds = new Set(["r1"]);
    const add = vi.fn(async () => ({
      id: "n-new",
      elementIds: ["r1"],
      body: "Updated body",
      createdAt: "2026-01-01T00:00:00Z",
    }));
    const store = createReviewStore({
      api: { add },
      canvas: {
        selectedIds: () => selected,
        describe: (ids) => {
          const map = new Map();
          for (const id of ids) {
            if (liveIds.has(id)) {
              map.set(id, { type: "rectangle", label: "Box" });
            }
          }
          return map;
        },
        focus: () => ({ focused: [], missing: [] }),
        setNotesOpen: vi.fn(),
        showSelectionHint: vi.fn(),
      },
    });

    const { unmount } = render(<ReviewSidebar store={store} />);
    act(() => {
      store.onOpen();
      store.onNotes(JSON.stringify({ notes: [] }));
    });

    // Disabled with explanation when nothing selected and no draft.
    const addButton = screen.getByTestId("notes-add-button");
    expect(addButton).toBeDisabled();
    expect(addButton).toHaveAttribute("aria-keyshortcuts", "N");
    expect(addButton).toHaveTextContent("N");
    expect(screen.getByTestId("notes-add-hint")).toBeInTheDocument();

    // Select r1 -> enabled -> click opens composer and focuses textarea.
    selected = ["r1"];
    act(() => {
      store.refreshTargets();
    });
    expect(screen.getByTestId("notes-add-button")).toBeEnabled();
    fireEvent.click(screen.getByTestId("notes-add-button"));
    const input = screen.getByTestId("note-composer-input");
    expect(input).toHaveFocus();
    expect(screen.getByTestId("note-composer-targets")).toHaveTextContent(
      "Box (r1)",
    );

    // Type text including 'n', go Back, resume via Resume Note, and survive sidebar unmount/remount (Library switch).
    fireEvent.change(input, { target: { value: "Note text" } });
    fireEvent.click(screen.getByTestId("note-composer-back"));
    expect(screen.getByTestId("notes-add-button")).toHaveTextContent(
      "Resume Note",
    );
    fireEvent.click(screen.getByTestId("notes-add-button"));
    expect(screen.getByTestId("note-composer-input")).toHaveValue("Note text");

    unmount();
    render(<ReviewSidebar store={store} />);
    expect(screen.getByTestId("note-composer-input")).toHaveValue("Note text");

    // Target disappears -> Save prompts missing ID -> Save anyway sends POST.
    liveIds.delete("r1");
    await act(async () => {
      fireEvent.click(screen.getByTestId("note-composer-save"));
    });
    expect(add).not.toHaveBeenCalled();
    expect(
      screen.getByTestId("note-composer-missing-warning"),
    ).toHaveTextContent("r1");
    expect(screen.getByTestId("note-composer-save")).toHaveTextContent(
      "Save anyway",
    );

    fireEvent.change(screen.getByTestId("note-composer-input"), {
      target: { value: "Updated body" },
    });
    await act(async () => {
      fireEvent.click(screen.getByTestId("note-composer-save"));
    });
    expect(add).toHaveBeenCalledWith(
      { elementIds: ["r1"], body: "Updated body" },
      expect.any(AbortSignal),
    );
  });

  it("opens Done Reviewing from the list, preserves draft across Back/switch, and copies without server requests", async () => {
    deviceState.current = {
      viewport: { isMobile: false, isLandscape: false },
      editor: { isMobile: false, canFitSidebar: true },
      isTouchScreen: false,
    };
    const writeText = vi.fn(async () => {});
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText },
    });
    const fetchSpy = vi.spyOn(globalThis, "fetch");
    const store = createReviewStore();

    const { unmount } = render(<ReviewSidebar store={store} />);
    act(() => {
      store.onOpen();
      store.onNotes(JSON.stringify({ notes: [] }));
    });

    fireEvent.click(screen.getByTestId("notes-done-reviewing-button"));
    expect(screen.getByTestId("verdict-form")).toBeInTheDocument();

    fireEvent.change(screen.getByTestId("verdict-select"), {
      target: { value: "approved" },
    });
    fireEvent.change(screen.getByTestId("verdict-global-note"), {
      target: { value: "Looks clean" },
    });

    // Back preserves verdict draft and exposes resume link.
    fireEvent.click(screen.getByTestId("verdict-back"));
    expect(
      screen.getByTestId("notes-resume-verdict-button"),
    ).toBeInTheDocument();

    // Reopen via unmount/remount resumes verdict mode and retains values.
    fireEvent.click(screen.getByTestId("notes-resume-verdict-button"));
    unmount();
    render(<ReviewSidebar store={store} />);
    expect(screen.getByTestId("verdict-select")).toHaveValue("approved");
    expect(screen.getByTestId("verdict-global-note")).toHaveValue(
      "Looks clean",
    );

    await act(async () => {
      fireEvent.click(screen.getByTestId("verdict-copy-button"));
    });
    expect(writeText).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId("verdict-copy-status")).toHaveTextContent(
      "Copied review to clipboard.",
    );
    expect(fetchSpy).not.toHaveBeenCalled();
    fetchSpy.mockRestore();
  });

  it("handles submit no-waiter fallback, live divergence copy, Try again, and delivered true preserving note draft", async () => {
    deviceState.current = {
      viewport: { isMobile: false, isLandscape: false },
      editor: { isMobile: false, canFitSidebar: true },
      isTouchScreen: false,
    };
    const writeText = vi.fn(async () => {});
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText },
    });
    const submit = vi
      .fn<ReviewApi["submit"]>()
      .mockResolvedValueOnce({ delivered: false })
      .mockResolvedValueOnce({ delivered: true });

    const store = createReviewStore({
      api: { submit },
      canvas: {
        selectedIds: () => ["r1"],
        describe: () => new Map([["r1", { type: "rectangle", label: "Box" }]]),
        focus: () => ({ focused: ["r1"], missing: [] }),
        setNotesOpen: vi.fn(),
        showSelectionHint: vi.fn(),
      },
    });

    render(<ReviewSidebar store={store} />);
    act(() => {
      store.onOpen();
      store.onNotes(
        JSON.stringify({
          notes: [
            {
              id: "n1",
              elementIds: ["r1"],
              body: "Original note",
              createdAt: "2026-01-01T00:00:00Z",
            },
          ],
        }),
      );
      store.startCompose();
      store.updateNoteBody("Keep me");
    });

    fireEvent.click(screen.getByTestId("note-composer-back"));
    fireEvent.click(screen.getByTestId("notes-done-reviewing-button"));
    fireEvent.change(screen.getByTestId("verdict-select"), {
      target: { value: "changes_requested" },
    });
    fireEvent.change(screen.getByTestId("verdict-global-note"), {
      target: { value: "Please adjust" },
    });

    await act(async () => {
      fireEvent.click(screen.getByTestId("verdict-submit-button"));
    });
    expect(screen.getByTestId("verdict-fallback-banner")).toHaveAttribute(
      "data-reason",
      "no_waiter",
    );

    // Live clear happens -> divergence shown -> Copy still copies original 1 note.
    act(() => {
      store.onNotes(JSON.stringify({ notes: [] }));
    });
    expect(screen.getByTestId("verdict-divergence-banner")).toHaveTextContent(
      "attempt had 1, live has 0",
    );
    await act(async () => {
      fireEvent.click(screen.getByTestId("verdict-copy-button"));
    });
    expect(writeText).toHaveBeenCalledWith(
      expect.stringContaining('1. targets=["r1"] body="Original note"'),
    );

    // Try again returns to editable review with list-changed notice and intact inputs.
    fireEvent.click(screen.getByTestId("verdict-try-again-button"));
    expect(
      screen.getByTestId("verdict-list-changed-notice"),
    ).toBeInTheDocument();
    expect(screen.getByTestId("verdict-select")).toHaveValue(
      "changes_requested",
    );
    expect(screen.getByTestId("verdict-global-note")).toHaveValue(
      "Please adjust",
    );

    await act(async () => {
      fireEvent.click(screen.getByTestId("verdict-submit-button"));
    });
    expect(screen.getByTestId("notes-mutation-notice")).toHaveTextContent(
      "delivered",
    );
    expect(screen.getByTestId("notes-add-button")).toHaveTextContent(
      "Resume Note",
    );
  });
});

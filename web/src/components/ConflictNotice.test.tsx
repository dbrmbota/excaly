import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  CONFLICT_NOTICE_EXIT_MS,
  ConflictNotice,
} from "@/components/ConflictNotice";
import type { SyncSnapshot, SyncSnapshotStore } from "@/sync/controller";

function snapshot(patch: Partial<SyncSnapshot>): SyncSnapshot {
  return {
    phase: "ready",
    connectionStatus: "connected",
    saveStatus: "idle",
    revision: 1,
    diskError: null,
    lastError: null,
    conflictNotice: null,
    ...patch,
  };
}

function makeStore(initial: SyncSnapshot) {
  let current = initial;
  const listeners = new Set<() => void>();
  const store: SyncSnapshotStore = {
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    getSnapshot: () => current,
  };
  const update = (next: SyncSnapshot) => {
    current = next;
    for (const listener of listeners) {
      listener();
    }
  };
  return { store, update };
}

describe("ConflictNotice", () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it("renders nothing when conflictNotice is null", () => {
    const { store } = makeStore(snapshot({ conflictNotice: null }));

    render(<ConflictNotice store={store} onDismiss={vi.fn()} />);

    expect(screen.queryByTestId("conflict-notice")).not.toBeInTheDocument();
  });

  it("reactively renders with accessible status semantics and animates out when cleared", () => {
    vi.useFakeTimers();
    const { store, update } = makeStore(snapshot({ conflictNotice: null }));

    render(<ConflictNotice store={store} onDismiss={vi.fn()} />);
    expect(screen.queryByTestId("conflict-notice")).not.toBeInTheDocument();

    act(() => {
      update(snapshot({ conflictNotice: { id: 1, revision: 4 } }));
    });

    const notice = screen.getByTestId("conflict-notice");
    expect(notice).toHaveAttribute("role", "status");
    expect(notice).toHaveAttribute("aria-live", "polite");
    expect(notice).toHaveAttribute("aria-atomic", "true");
    expect(notice).toHaveAttribute("data-revision", "4");
    expect(notice).toHaveTextContent(
      "File changed on disk — reloaded latest version",
    );

    expect(notice).toHaveAttribute("data-state", "open");

    act(() => {
      update(snapshot({ conflictNotice: null }));
    });

    expect(screen.getByTestId("conflict-notice")).toHaveAttribute(
      "data-state",
      "closing",
    );

    act(() => {
      vi.advanceTimersByTime(CONFLICT_NOTICE_EXIT_MS);
    });

    expect(screen.queryByTestId("conflict-notice")).not.toBeInTheDocument();
  });

  it("invokes onDismiss when the dismiss button is clicked", () => {
    const onDismiss = vi.fn();
    const { store } = makeStore(
      snapshot({ conflictNotice: { id: 2, revision: 5 } }),
    );

    render(<ConflictNotice store={store} onDismiss={onDismiss} />);
    fireEvent.click(screen.getByTestId("conflict-notice-dismiss"));

    expect(onDismiss).toHaveBeenCalledTimes(1);
  });
});

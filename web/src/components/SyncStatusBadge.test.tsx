import { act, render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import {
  deriveSyncBadgeState,
  SyncStatusBadge,
} from "@/components/SyncStatusBadge";
import type { ChromeTone } from "@/components/ui/tone";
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

type BadgeCase = {
  readonly description: string;
  readonly snapshot: SyncSnapshot;
  readonly key: string;
  readonly label: string;
  readonly tone: ChromeTone;
  readonly pulse: boolean;
};

describe("deriveSyncBadgeState", () => {
  it.each<BadgeCase>([
    {
      description: "disconnected wins over save errors",
      snapshot: snapshot({
        connectionStatus: "disconnected",
        saveStatus: "error",
      }),
      key: "disconnected",
      label: "Disconnected",
      tone: "danger",
      pulse: false,
    },
    {
      description: "reconnecting wins over save errors",
      snapshot: snapshot({
        connectionStatus: "reconnecting",
        saveStatus: "error",
      }),
      key: "reconnecting",
      label: "Reconnecting",
      tone: "warning",
      pulse: true,
    },
    {
      description: "a save error wins over a sync error",
      snapshot: snapshot({ saveStatus: "error", phase: "error" }),
      key: "save-error",
      label: "Save failed",
      tone: "danger",
      pulse: false,
    },
    {
      description: "a sync error",
      snapshot: snapshot({ phase: "error" }),
      key: "sync-error",
      label: "Sync error",
      tone: "danger",
      pulse: false,
    },
    {
      description: "an invalid disk pauses over pending saves",
      snapshot: snapshot({ phase: "invalid", saveStatus: "pending" }),
      key: "paused",
      label: "Sync paused",
      tone: "warning",
      pulse: false,
    },
    {
      description: "an in-flight saving wins over an invalid disk",
      snapshot: snapshot({ phase: "invalid", saveStatus: "saving" }),
      key: "saving",
      label: "Saving",
      tone: "info",
      pulse: true,
    },
    {
      description: "a save error wins over an invalid disk",
      snapshot: snapshot({ phase: "invalid", saveStatus: "error" }),
      key: "save-error",
      label: "Save failed",
      tone: "danger",
      pulse: false,
    },
    {
      description: "a pending edit is saving",
      snapshot: snapshot({ saveStatus: "pending" }),
      key: "saving",
      label: "Saving",
      tone: "info",
      pulse: true,
    },
    {
      description: "an in-flight PUT is saving",
      snapshot: snapshot({ saveStatus: "saving" }),
      key: "saving",
      label: "Saving",
      tone: "info",
      pulse: true,
    },
    {
      description: "a clean save is saved",
      snapshot: snapshot({ saveStatus: "saved" }),
      key: "saved",
      label: "Saved",
      tone: "success",
      pulse: false,
    },
    {
      description: "a connecting stream",
      snapshot: snapshot({ connectionStatus: "connecting" }),
      key: "connecting",
      label: "Connecting",
      tone: "neutral",
      pulse: true,
    },
    {
      description: "a loading scene",
      snapshot: snapshot({ phase: "loading" }),
      key: "connecting",
      label: "Connecting",
      tone: "neutral",
      pulse: true,
    },
    {
      description: "an idle connected stream",
      snapshot: snapshot({}),
      key: "connected",
      label: "Connected",
      tone: "success",
      pulse: false,
    },
  ])("$description", ({ snapshot: state, key, label, tone, pulse }) => {
    expect(deriveSyncBadgeState(state)).toEqual({ key, label, tone, pulse });
  });
});

describe("SyncStatusBadge", () => {
  it("re-renders when the store snapshot changes", () => {
    let current = snapshot({});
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

    render(<SyncStatusBadge store={store} />);
    expect(screen.getByTestId("sync-status-badge")).toHaveTextContent(
      "Connected",
    );

    act(() => {
      current = snapshot({ saveStatus: "saving" });
      for (const listener of listeners) {
        listener();
      }
    });

    expect(screen.getByTestId("sync-status-badge")).toHaveTextContent("Saving");
  });

  it("renders an unboxed polite status with tone dot and pulse", () => {
    const state = snapshot({ connectionStatus: "reconnecting" });
    const store: SyncSnapshotStore = {
      subscribe: () => () => {},
      getSnapshot: () => state,
    };

    render(<SyncStatusBadge store={store} />);

    const badge = screen.getByTestId("sync-status-badge");
    expect(badge).toHaveAttribute("role", "status");
    expect(badge).toHaveAttribute("aria-live", "polite");
    expect(badge).toHaveAttribute("data-status", "reconnecting");
    expect(badge).toHaveTextContent("Reconnecting");
    expect(badge.className).not.toMatch(/\b(bg-|border|shadow|rounded)/);

    const dot = badge.querySelector('[aria-hidden="true"]');
    expect(dot).not.toBeNull();
    expect(dot).toHaveClass("bg-tone-warning", "animate-pulse");
  });

  it("omits pulse when the derived state is steady", () => {
    const state = snapshot({ connectionStatus: "connected" });
    const store: SyncSnapshotStore = {
      subscribe: () => () => {},
      getSnapshot: () => state,
    };

    render(<SyncStatusBadge store={store} />);

    const dot = screen
      .getByTestId("sync-status-badge")
      .querySelector('[aria-hidden="true"]');
    expect(dot).toHaveClass("bg-tone-success");
    expect(dot).not.toHaveClass("animate-pulse");
  });

  it("renders the numeric revision as data-revision", () => {
    const state = snapshot({ revision: 7 });
    const store: SyncSnapshotStore = {
      subscribe: () => () => {},
      getSnapshot: () => state,
    };

    render(<SyncStatusBadge store={store} />);

    expect(screen.getByTestId("sync-status-badge")).toHaveAttribute(
      "data-revision",
      "7",
    );
  });

  it("renders an empty data-revision when revision is null", () => {
    const state = snapshot({ revision: null });
    const store: SyncSnapshotStore = {
      subscribe: () => () => {},
      getSnapshot: () => state,
    };

    render(<SyncStatusBadge store={store} />);

    expect(screen.getByTestId("sync-status-badge")).toHaveAttribute(
      "data-revision",
      "",
    );
  });
});

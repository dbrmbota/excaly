import { act, fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { InvalidDiskBanner } from "@/components/InvalidDiskBanner";
import type { SyncSnapshot, SyncSnapshotStore } from "@/sync/controller";

const FULL_ERROR =
  "ParseError: unexpected end of JSON input at line 1 column 8 in /tmp/scene.excalidraw";

function snapshot(patch: Partial<SyncSnapshot> = {}): SyncSnapshot {
  return {
    phase: "invalid",
    connectionStatus: "connected",
    saveStatus: "idle",
    revision: 4,
    diskError: FULL_ERROR,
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

// jsdom has no layout; approximate monospace text width so long errors overflow.
Object.defineProperty(HTMLElement.prototype, "clientWidth", {
  configurable: true,
  get: () => 200,
});
Object.defineProperty(HTMLElement.prototype, "scrollWidth", {
  configurable: true,
  get(this: HTMLElement) {
    return (this.textContent?.length ?? 0) * 7;
  },
});

describe("InvalidDiskBanner", () => {
  it("renders nothing when the phase is not invalid", () => {
    const { store } = makeStore(snapshot({ phase: "ready", diskError: null }));

    render(<InvalidDiskBanner store={store} onOverwrite={vi.fn()} />);

    expect(screen.queryByTestId("invalid-disk-banner")).not.toBeInTheDocument();
  });

  it("renders nothing while a force-overwrite is saving", () => {
    const { store } = makeStore(snapshot({ saveStatus: "saving" }));

    render(<InvalidDiskBanner store={store} onOverwrite={vi.fn()} />);

    expect(screen.queryByTestId("invalid-disk-banner")).not.toBeInTheDocument();
  });

  it("renders an alert with revision and disk error summary when invalid", () => {
    const { store } = makeStore(snapshot());

    render(<InvalidDiskBanner store={store} onOverwrite={vi.fn()} />);

    const banner = screen.getByTestId("invalid-disk-banner");
    expect(banner).toHaveAttribute("role", "alert");
    expect(banner).toHaveAttribute("data-revision", "4");
    expect(banner).toHaveAttribute("data-confirming", "false");
    expect(banner).toHaveTextContent(FULL_ERROR);
    expect(screen.getByTestId("invalid-disk-overwrite")).toHaveTextContent(
      "Overwrite disk",
    );
    expect(screen.getByTestId("invalid-disk-details-toggle")).toHaveTextContent(
      "Details",
    );
    expect(screen.getByTestId("invalid-disk-details-toggle")).toHaveAttribute(
      "aria-expanded",
      "false",
    );
    expect(screen.getByTestId("invalid-disk-error-details")).toHaveClass(
      "truncate",
    );
    expect(
      screen.queryByTestId("invalid-disk-overwrite-error"),
    ).not.toBeInTheDocument();
  });

  it("hides Details when the error fits on one line", () => {
    const { store } = makeStore(snapshot({ diskError: "bad" }));

    render(<InvalidDiskBanner store={store} onOverwrite={vi.fn()} />);

    expect(screen.getByTestId("invalid-disk-banner")).toBeInTheDocument();
    expect(screen.getByTestId("invalid-disk-error-details")).toHaveTextContent(
      "bad",
    );
    expect(
      screen.queryByTestId("invalid-disk-details-toggle"),
    ).not.toBeInTheDocument();
  });

  it("arms confirmation without invoking onOverwrite, and Cancel disarms", () => {
    const onOverwrite = vi.fn();
    const { store } = makeStore(snapshot());

    render(<InvalidDiskBanner store={store} onOverwrite={onOverwrite} />);

    fireEvent.click(screen.getByTestId("invalid-disk-overwrite"));
    expect(onOverwrite).not.toHaveBeenCalled();
    expect(screen.getByTestId("invalid-disk-banner")).toHaveAttribute(
      "data-confirming",
      "true",
    );
    expect(screen.getByTestId("invalid-disk-confirm")).toHaveTextContent(
      "Confirm overwrite",
    );

    fireEvent.click(screen.getByTestId("invalid-disk-cancel"));
    expect(onOverwrite).not.toHaveBeenCalled();
    expect(screen.getByTestId("invalid-disk-banner")).toHaveAttribute(
      "data-confirming",
      "false",
    );
    expect(
      screen.queryByTestId("invalid-disk-confirm"),
    ).not.toBeInTheDocument();
  });

  it("disarms confirmation on Escape without invoking onOverwrite", () => {
    const onOverwrite = vi.fn();
    const { store } = makeStore(snapshot());

    render(<InvalidDiskBanner store={store} onOverwrite={onOverwrite} />);

    fireEvent.click(screen.getByTestId("invalid-disk-overwrite"));
    expect(screen.getByTestId("invalid-disk-banner")).toHaveAttribute(
      "data-confirming",
      "true",
    );

    fireEvent.keyDown(document, { key: "Escape" });
    expect(onOverwrite).not.toHaveBeenCalled();
    expect(screen.getByTestId("invalid-disk-banner")).toHaveAttribute(
      "data-confirming",
      "false",
    );
  });

  it("disarms confirmation when the revision advances", () => {
    const onOverwrite = vi.fn();
    const { store, update } = makeStore(snapshot());

    render(<InvalidDiskBanner store={store} onOverwrite={onOverwrite} />);

    fireEvent.click(screen.getByTestId("invalid-disk-overwrite"));
    expect(screen.getByTestId("invalid-disk-banner")).toHaveAttribute(
      "data-confirming",
      "true",
    );

    act(() => {
      update(snapshot({ revision: 5, diskError: "newer bad disk" }));
    });

    expect(onOverwrite).not.toHaveBeenCalled();
    expect(screen.getByTestId("invalid-disk-banner")).toHaveAttribute(
      "data-revision",
      "5",
    );
    expect(screen.getByTestId("invalid-disk-banner")).toHaveAttribute(
      "data-confirming",
      "false",
    );
    expect(
      screen.queryByTestId("invalid-disk-confirm"),
    ).not.toBeInTheDocument();
  });

  it("invokes onOverwrite once on Confirm overwrite and disarms", () => {
    const onOverwrite = vi.fn();
    const { store } = makeStore(snapshot());

    render(<InvalidDiskBanner store={store} onOverwrite={onOverwrite} />);

    fireEvent.click(screen.getByTestId("invalid-disk-overwrite"));
    fireEvent.click(screen.getByTestId("invalid-disk-confirm"));

    expect(onOverwrite).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId("invalid-disk-banner")).toHaveAttribute(
      "data-confirming",
      "false",
    );
  });

  it("expands and collapses the full error details with aria wiring", () => {
    const { store } = makeStore(snapshot());

    render(<InvalidDiskBanner store={store} onOverwrite={vi.fn()} />);

    const toggle = screen.getByTestId("invalid-disk-details-toggle");
    const controls = toggle.getAttribute("aria-controls");
    expect(controls).toBeTruthy();

    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    expect(toggle).toHaveTextContent("Hide details");
    const details = screen.getByTestId("invalid-disk-error-details");
    expect(details).toHaveAttribute("id", controls);
    expect(details).toHaveTextContent(FULL_ERROR);
    expect(details).not.toHaveClass("truncate");

    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    expect(toggle).toHaveTextContent("Details");
    expect(screen.getByTestId("invalid-disk-error-details")).toHaveClass(
      "truncate",
    );
  });

  it("resets the details panel to collapsed when the banner hides and returns", () => {
    const { store, update } = makeStore(snapshot());

    render(<InvalidDiskBanner store={store} onOverwrite={vi.fn()} />);

    fireEvent.click(screen.getByTestId("invalid-disk-details-toggle"));
    expect(
      screen.getByTestId("invalid-disk-error-details"),
    ).toBeInTheDocument();

    act(() => {
      update(snapshot({ phase: "ready", diskError: null }));
    });
    expect(screen.queryByTestId("invalid-disk-banner")).not.toBeInTheDocument();

    act(() => {
      update(snapshot());
    });
    expect(screen.getByTestId("invalid-disk-banner")).toBeInTheDocument();
    expect(screen.getByTestId("invalid-disk-details-toggle")).toHaveAttribute(
      "aria-expanded",
      "false",
    );
    expect(screen.getByTestId("invalid-disk-error-details")).toHaveClass(
      "truncate",
    );
  });

  it("shows the overwrite failure inline while keeping overwrite actionable", () => {
    const onOverwrite = vi.fn();
    const { store } = makeStore(
      snapshot({ saveStatus: "error", lastError: "write failed" }),
    );

    render(<InvalidDiskBanner store={store} onOverwrite={onOverwrite} />);

    expect(
      screen.getByTestId("invalid-disk-overwrite-error"),
    ).toHaveTextContent("Overwrite failed: write failed");

    fireEvent.click(screen.getByTestId("invalid-disk-overwrite"));
    fireEvent.click(screen.getByTestId("invalid-disk-confirm"));
    expect(onOverwrite).toHaveBeenCalledTimes(1);
  });
});

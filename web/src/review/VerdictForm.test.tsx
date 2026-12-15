import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { PrepareCopyResult } from "@/review/store";
import type { Note, ReviewDraft } from "@/review/types";
import { VerdictForm } from "@/review/VerdictForm";

const sampleNotes: Note[] = [
  {
    id: "n1",
    elementIds: ["r1"],
    body: "Check timeout",
    createdAt: "2026-01-01T00:00:00Z",
  },
];

const sampleNotesCopy: Note[] = [
  {
    id: "n1",
    elementIds: ["r1"],
    body: "Check timeout",
    createdAt: "2026-01-01T00:00:00Z",
  },
];

const reorderedNotes: Note[] = [
  {
    id: "n2",
    elementIds: ["r2"],
    body: "Second",
    createdAt: "2026-01-01T00:01:00Z",
  },
  ...sampleNotes,
];

function setClipboard(impl: ((text: string) => Promise<void>) | undefined) {
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: impl ? { writeText: impl } : undefined,
  });
}

describe("VerdictForm", () => {
  afterEach(() => {
    setClipboard(undefined);
  });

  it("requires verdict, renders all native options independent of count, and warns on unsaved note draft", () => {
    const onChangeVerdict = vi.fn();
    const onResumeNoteDraft = vi.fn();
    const draft: ReviewDraft = { verdict: null, globalNote: "" };

    render(
      <VerdictForm
        draft={draft}
        notes={[]}
        freshness="ready"
        connection="open"
        mutation={null}
        verdictSubmit={null}
        verdictListChangedNotice={null}
        hasNoteDraft
        onBack={vi.fn()}
        onResumeNoteDraft={onResumeNoteDraft}
        onChangeVerdict={onChangeVerdict}
        onChangeGlobalNote={vi.fn()}
        onPrepareCopy={() => ({ ok: false, reason: "Choose a verdict" })}
        onSubmit={vi.fn()}
        onTryAgain={vi.fn()}
      />,
    );

    const select = screen.getByTestId("verdict-select") as HTMLSelectElement;
    expect(select).toHaveAttribute("aria-label", "Verdict");
    expect(select.required).toBe(true);
    expect(select.value).toBe("");
    expect(screen.getByTestId("verdict-dot")).toHaveClass(
      "bg-[var(--color-border-outline-variant)]",
    );
    expect([...select.options].map((o) => [o.value, o.textContent])).toEqual([
      ["", "Choose a verdict"],
      ["approved", "Approved"],
      ["approved_with_notes", "Approved with notes"],
      ["changes_requested", "Changes requested"],
    ]);

    expect(screen.getByTestId("verdict-submit-button")).toBeDisabled();
    expect(screen.getByTestId("verdict-copy-button")).toBeDisabled();
    expect(
      screen.getByTestId("verdict-unsaved-note-warning"),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("verdict-resume-note-draft"));
    expect(onResumeNoteDraft).toHaveBeenCalledTimes(1);

    fireEvent.change(select, { target: { value: "approved_with_notes" } });
    expect(onChangeVerdict).toHaveBeenCalledWith("approved_with_notes");
    expect(screen.getByTestId("verdict-global-note").className).toContain(
      "resize-none",
    );
    fireEvent.change(select, { target: { value: "" } });
    expect(onChangeVerdict).toHaveBeenCalledWith(null);
  });

  it("blocks absent list or active mutation, and requires explicit Copy stale review", () => {
    const { rerender } = render(
      <VerdictForm
        draft={{ verdict: "approved", globalNote: "" }}
        notes={null}
        freshness="loading"
        connection="open"
        mutation={null}
        verdictSubmit={null}
        verdictListChangedNotice={null}
        hasNoteDraft={false}
        onBack={vi.fn()}
        onResumeNoteDraft={vi.fn()}
        onChangeVerdict={vi.fn()}
        onChangeGlobalNote={vi.fn()}
        onPrepareCopy={() => ({ ok: false, reason: "Loading" })}
        onSubmit={vi.fn()}
        onTryAgain={vi.fn()}
      />,
    );
    expect(screen.getByTestId("verdict-submit-button")).toBeDisabled();
    expect(screen.getByTestId("verdict-copy-button")).toBeDisabled();
    expect(screen.getByTestId("verdict-unavailable-reason")).toHaveTextContent(
      "Notes have not loaded yet",
    );

    rerender(
      <VerdictForm
        draft={{ verdict: "approved", globalNote: "" }}
        notes={sampleNotes}
        freshness="ready"
        connection="open"
        mutation={{
          phase: "updating",
          kind: "add",
          noteId: "n2",
          message: "Updating...",
        }}
        verdictSubmit={null}
        verdictListChangedNotice={null}
        hasNoteDraft={false}
        onBack={vi.fn()}
        onResumeNoteDraft={vi.fn()}
        onChangeVerdict={vi.fn()}
        onChangeGlobalNote={vi.fn()}
        onPrepareCopy={() => ({ ok: false, reason: "Pending" })}
        onSubmit={vi.fn()}
        onTryAgain={vi.fn()}
      />,
    );
    expect(screen.getByTestId("verdict-submit-button")).toBeDisabled();
    expect(screen.getByTestId("verdict-copy-button")).toBeDisabled();
    expect(screen.getByTestId("verdict-unavailable-reason")).toHaveTextContent(
      "Finish or refresh",
    );

    rerender(
      <VerdictForm
        draft={{ verdict: "approved", globalNote: "" }}
        notes={sampleNotes}
        freshness="stale"
        connection="open"
        mutation={null}
        verdictSubmit={null}
        verdictListChangedNotice={null}
        hasNoteDraft={false}
        onBack={vi.fn()}
        onResumeNoteDraft={vi.fn()}
        onChangeVerdict={vi.fn()}
        onChangeGlobalNote={vi.fn()}
        onPrepareCopy={() => ({ ok: true, text: "stale text", stale: true })}
        onSubmit={vi.fn()}
        onTryAgain={vi.fn()}
      />,
    );
    expect(screen.getByTestId("verdict-stale-warning")).toBeInTheDocument();
    expect(screen.getByTestId("verdict-submit-button")).toBeDisabled();
    expect(screen.getByTestId("verdict-copy-button")).toBeEnabled();
    expect(screen.getByTestId("verdict-copy-button")).toHaveTextContent(
      "Copy stale review",
    );
  });

  it("calls navigator.clipboard.writeText synchronously during gesture, ignores obsolete completions, and falls back on denial/absence", async () => {
    let resolveWrite!: () => void;
    let rejectWrite!: (err: unknown) => void;
    const writeText = vi
      .fn<(text: string) => Promise<void>>()
      .mockImplementationOnce(
        () =>
          new Promise<void>((res, rej) => {
            resolveWrite = res;
            rejectWrite = rej;
          }),
      )
      .mockImplementationOnce(
        () =>
          new Promise<void>((res, rej) => {
            resolveWrite = res;
            rejectWrite = rej;
          }),
      );
    setClipboard(writeText);

    const exactText = "Verdict: Approved (approved)";
    const onPrepareCopy = vi.fn<() => PrepareCopyResult>(() => ({
      ok: true,
      text: exactText,
      stale: false,
    }));

    const { rerender, unmount } = render(
      <VerdictForm
        draft={{ verdict: "approved", globalNote: "v1" }}
        notes={sampleNotes}
        freshness="ready"
        connection="open"
        mutation={null}
        verdictSubmit={null}
        verdictListChangedNotice={null}
        hasNoteDraft={false}
        onBack={vi.fn()}
        onResumeNoteDraft={vi.fn()}
        onChangeVerdict={vi.fn()}
        onChangeGlobalNote={vi.fn()}
        onPrepareCopy={onPrepareCopy}
        onSubmit={vi.fn()}
        onTryAgain={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByTestId("verdict-copy-button"));
    expect(writeText).toHaveBeenCalledTimes(1);
    expect(writeText).toHaveBeenCalledWith(exactText);
    // Not announced until promise resolves.
    expect(screen.queryByTestId("verdict-copy-status")).not.toBeInTheDocument();

    // Draft changes before promise resolves -> obsolete completion is ignored!
    rerender(
      <VerdictForm
        draft={{ verdict: "approved", globalNote: "v2" }}
        notes={sampleNotes}
        freshness="ready"
        connection="open"
        mutation={null}
        verdictSubmit={null}
        verdictListChangedNotice={null}
        hasNoteDraft={false}
        onBack={vi.fn()}
        onResumeNoteDraft={vi.fn()}
        onChangeVerdict={vi.fn()}
        onChangeGlobalNote={vi.fn()}
        onPrepareCopy={onPrepareCopy}
        onSubmit={vi.fn()}
        onTryAgain={vi.fn()}
      />,
    );
    await act(async () => {
      resolveWrite();
    });
    expect(screen.queryByTestId("verdict-copy-status")).not.toBeInTheDocument();

    // Denial opens and focuses selectable read-only fallback with identical text.
    fireEvent.click(screen.getByTestId("verdict-copy-button"));
    await act(async () => {
      rejectWrite(new DOMException("Denied", "NotAllowedError"));
    });
    const fallback = screen.getByTestId(
      "verdict-copy-fallback",
    ) as HTMLTextAreaElement;
    expect(fallback).toHaveFocus();
    expect(fallback.readOnly).toBe(true);
    expect(fallback.value).toBe(exactText);

    // Absent clipboard immediately opens focused fallback without throwing.
    unmount();
    setClipboard(undefined);
    render(
      <VerdictForm
        draft={{ verdict: "approved", globalNote: "v2" }}
        notes={sampleNotes}
        freshness="ready"
        connection="open"
        mutation={null}
        verdictSubmit={null}
        verdictListChangedNotice={null}
        hasNoteDraft={false}
        onBack={vi.fn()}
        onResumeNoteDraft={vi.fn()}
        onChangeVerdict={vi.fn()}
        onChangeGlobalNote={vi.fn()}
        onPrepareCopy={onPrepareCopy}
        onSubmit={vi.fn()}
        onTryAgain={vi.fn()}
      />,
    );
    fireEvent.click(screen.getByTestId("verdict-copy-button"));
    const fallbackAbsent = screen.getByTestId(
      "verdict-copy-fallback",
    ) as HTMLTextAreaElement;
    expect(fallbackAbsent).toHaveFocus();
    expect(fallbackAbsent.value).toBe(exactText);
  });

  it("locks inputs while sending, displays rejection error, and renders fallback divergence by value/order with Try again", () => {
    const onSubmit = vi.fn();
    const onTryAgain = vi.fn();
    const attempt = {
      verdict: "changes_requested" as const,
      globalNote: "Retry once",
      notes: sampleNotes,
    };

    const { rerender } = render(
      <VerdictForm
        draft={{ verdict: "changes_requested", globalNote: "Retry once" }}
        notes={sampleNotes}
        freshness="ready"
        connection="open"
        mutation={{ phase: "pending", kind: "submit" }}
        verdictSubmit={{ phase: "sending", attempt }}
        verdictListChangedNotice={null}
        hasNoteDraft={false}
        onBack={vi.fn()}
        onResumeNoteDraft={vi.fn()}
        onChangeVerdict={vi.fn()}
        onChangeGlobalNote={vi.fn()}
        onPrepareCopy={() => ({ ok: false, reason: "Sending" })}
        onSubmit={onSubmit}
        onTryAgain={onTryAgain}
      />,
    );

    expect(screen.getByTestId("verdict-select")).toBeDisabled();
    expect(screen.getByTestId("verdict-global-note")).toBeDisabled();
    expect(screen.getByTestId("verdict-submit-button")).toBeDisabled();
    expect(screen.getByTestId("verdict-submit-button")).toHaveTextContent(
      "Submitting...",
    );
    expect(screen.getByTestId("verdict-copy-button")).toBeDisabled();
    expect(screen.queryByTestId("verdict-cancel")).not.toBeInTheDocument();

    // Rejection error keeps form editable.
    rerender(
      <VerdictForm
        draft={{ verdict: "changes_requested", globalNote: "Retry once" }}
        notes={sampleNotes}
        freshness="ready"
        connection="open"
        mutation={null}
        verdictSubmit={{ phase: "error", message: "400 invalid verdict" }}
        verdictListChangedNotice={null}
        hasNoteDraft={false}
        onBack={vi.fn()}
        onResumeNoteDraft={vi.fn()}
        onChangeVerdict={vi.fn()}
        onChangeGlobalNote={vi.fn()}
        onPrepareCopy={() => ({ ok: true, text: "copy", stale: false })}
        onSubmit={onSubmit}
        onTryAgain={onTryAgain}
      />,
    );
    expect(screen.getByTestId("verdict-submit-error")).toHaveTextContent(
      "400 invalid verdict",
    );
    expect(screen.getByTestId("verdict-select")).toBeEnabled();
    expect(screen.getByTestId("verdict-submit-button")).toBeEnabled();
    expect(screen.getByTestId("verdict-submit-button")).toHaveTextContent(
      "Submit review",
    );

    // Fallback with a NEW array reference containing identical notes -> NO divergence banner.
    rerender(
      <VerdictForm
        draft={{ verdict: "changes_requested", globalNote: "Retry once" }}
        notes={sampleNotesCopy}
        freshness="ready"
        connection="open"
        mutation={null}
        verdictSubmit={{
          phase: "fallback",
          reason: "no_waiter",
          message: "No agent is waiting.",
          attempt,
        }}
        verdictListChangedNotice={null}
        hasNoteDraft={false}
        onBack={vi.fn()}
        onResumeNoteDraft={vi.fn()}
        onChangeVerdict={vi.fn()}
        onChangeGlobalNote={vi.fn()}
        onPrepareCopy={() => ({ ok: true, text: "frozen", stale: false })}
        onSubmit={onSubmit}
        onTryAgain={onTryAgain}
      />,
    );
    expect(screen.getByTestId("verdict-fallback-banner")).toHaveAttribute(
      "data-reason",
      "no_waiter",
    );
    expect(
      screen.queryByTestId("verdict-divergence-banner"),
    ).not.toBeInTheDocument();

    // Live notes change order/count -> divergence banner appears; Copy still enabled; Try again invokes callback.
    rerender(
      <VerdictForm
        draft={{ verdict: "changes_requested", globalNote: "Retry once" }}
        notes={reorderedNotes}
        freshness="ready"
        connection="open"
        mutation={null}
        verdictSubmit={{
          phase: "fallback",
          reason: "uncertain",
          message: "Delivery unknown.",
          attempt,
        }}
        verdictListChangedNotice={null}
        hasNoteDraft={false}
        onBack={vi.fn()}
        onResumeNoteDraft={vi.fn()}
        onChangeVerdict={vi.fn()}
        onChangeGlobalNote={vi.fn()}
        onPrepareCopy={() => ({ ok: true, text: "frozen", stale: false })}
        onSubmit={onSubmit}
        onTryAgain={onTryAgain}
      />,
    );
    expect(screen.getByTestId("verdict-fallback-banner")).toHaveAttribute(
      "data-reason",
      "uncertain",
    );
    expect(screen.getByTestId("verdict-divergence-banner")).toHaveTextContent(
      "attempt had 1, live has 2",
    );
    expect(screen.getByTestId("verdict-copy-button")).toBeEnabled();
    fireEvent.click(screen.getByTestId("verdict-try-again-button"));
    expect(onTryAgain).toHaveBeenCalledTimes(1);
  });
});

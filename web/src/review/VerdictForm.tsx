import type { ReactElement } from "react";
import { useEffect, useId, useRef, useState } from "react";
import { CleanTextarea } from "@/review/CleanTextarea";
import { notesEqual, type PrepareCopyResult } from "@/review/store";
import type {
  MutationState,
  Note,
  NotesFreshness,
  ReviewConnectionStatus,
  ReviewDraft,
  Verdict,
  VerdictSubmitState,
} from "@/review/types";

interface VerdictFormProps {
  readonly draft: ReviewDraft;
  readonly notes: readonly Note[] | null;
  readonly freshness: NotesFreshness;
  readonly connection: ReviewConnectionStatus;
  readonly mutation: MutationState | null;
  readonly verdictSubmit: VerdictSubmitState | null;
  readonly verdictListChangedNotice: string | null;
  readonly hasNoteDraft: boolean;
  readonly onBack: () => void;
  readonly onResumeNoteDraft: () => void;
  readonly onChangeVerdict: (verdict: Verdict | null) => void;
  readonly onChangeGlobalNote: (globalNote: string) => void;
  readonly onPrepareCopy: (options?: {
    readonly allowStale?: boolean;
  }) => PrepareCopyResult;
  readonly onSubmit: () => void;
  readonly onTryAgain: () => void;
}

type CopyState =
  | { readonly kind: "copied"; readonly stale: boolean }
  | {
      readonly kind: "fallback";
      readonly text: string;
      readonly reason: string;
    }
  | { readonly kind: "error"; readonly message: string };

const VERDICT_DOT_TONE: Record<Verdict, string> = {
  approved: "bg-tone-success",
  approved_with_notes: "bg-tone-info",
  changes_requested: "bg-tone-warning",
};

const VERDICT_LABELS: Record<Verdict, string> = {
  approved: "Approved",
  approved_with_notes: "Approved with notes",
  changes_requested: "Changes requested",
};

function parseVerdictValue(value: string): Verdict | null {
  if (
    value === "approved" ||
    value === "approved_with_notes" ||
    value === "changes_requested"
  ) {
    return value;
  }
  return null;
}

export function VerdictForm({
  draft,
  notes,
  freshness,
  connection,
  mutation,
  verdictSubmit,
  verdictListChangedNotice,
  hasNoteDraft,
  onBack,
  onResumeNoteDraft,
  onChangeVerdict,
  onChangeGlobalNote,
  onPrepareCopy,
  onSubmit,
  onTryAgain,
}: VerdictFormProps): ReactElement {
  const [copyState, setCopyState] = useState<CopyState | null>(null);
  const copySeqRef = useRef(0);
  const mountedRef = useRef(true);
  const fallbackRef = useRef<HTMLTextAreaElement | null>(null);
  const globalNoteId = useId();
  const stateKey =
    verdictSubmit?.phase === "fallback"
      ? `fallback:${verdictSubmit.reason}:${verdictSubmit.attempt.verdict}:${verdictSubmit.attempt.globalNote}:${verdictSubmit.attempt.notes.length}`
      : `editing:${freshness}:${connection}:${draft.verdict ?? ""}:${draft.globalNote}:${notes?.length ?? -1}:${mutation?.phase ?? ""}`;
  const lastStateKeyRef = useRef(stateKey);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      copySeqRef.current += 1;
    };
  }, []);

  useEffect(() => {
    if (lastStateKeyRef.current !== stateKey) {
      lastStateKeyRef.current = stateKey;
      copySeqRef.current += 1;
      setCopyState(null);
    }
  }, [stateKey]);

  const fallbackText = copyState?.kind === "fallback" ? copyState.text : null;

  useEffect(() => {
    if (fallbackText !== null && fallbackRef.current) {
      fallbackRef.current.focus();
      fallbackRef.current.select();
    }
  }, [fallbackText]);

  const isFallback = verdictSubmit?.phase === "fallback";
  const isSending = verdictSubmit?.phase === "sending";
  const isStale = notes !== null && freshness !== "ready";
  const unavailableReason =
    notes === null
      ? "Notes have not loaded yet; cannot submit or copy review."
      : mutation !== null && !isSending
        ? "Finish or refresh the current notes update before submitting or copying."
        : connection !== "open"
          ? "Notes connection is not open; submit is disabled."
          : null;
  const canCopy = isFallback
    ? true
    : !isSending &&
      draft.verdict !== null &&
      notes !== null &&
      mutation === null;
  const canSubmit =
    !isSending &&
    !isFallback &&
    draft.verdict !== null &&
    notes !== null &&
    freshness === "ready" &&
    connection === "open" &&
    mutation === null;

  const handleCopyClick = () => {
    copySeqRef.current += 1;
    const seq = copySeqRef.current;
    const prepared = onPrepareCopy({ allowStale: !isFallback && isStale });
    if (!prepared.ok) {
      setCopyState({ kind: "error", message: prepared.reason });
      return;
    }
    const clipboard =
      typeof navigator !== "undefined" ? navigator.clipboard : undefined;
    if (!clipboard || typeof clipboard.writeText !== "function") {
      setCopyState({
        kind: "fallback",
        text: prepared.text,
        reason:
          "Clipboard is unavailable. Copy the review text below manually.",
      });
      return;
    }

    let writePromise: Promise<void>;
    try {
      writePromise = clipboard.writeText(prepared.text);
    } catch {
      setCopyState({
        kind: "fallback",
        text: prepared.text,
        reason: "Clipboard access failed. Copy the review text below manually.",
      });
      return;
    }

    writePromise.then(
      () => {
        if (!mountedRef.current || seq !== copySeqRef.current) {
          return;
        }
        setCopyState({ kind: "copied", stale: prepared.stale });
      },
      () => {
        if (!mountedRef.current || seq !== copySeqRef.current) {
          return;
        }
        setCopyState({
          kind: "fallback",
          text: prepared.text,
          reason:
            "Clipboard permission denied. Copy the review text below manually.",
        });
      },
    );
  };

  const renderCopyFeedback = () => (
    <>
      {copyState?.kind === "copied" ? (
        <p
          role="status"
          aria-live="polite"
          data-testid="verdict-copy-status"
          className="text-xs font-medium text-tone-success"
        >
          {copyState.stale
            ? "Copied last known (stale) review to clipboard."
            : isFallback
              ? "Copied frozen review attempt to clipboard."
              : "Copied review to clipboard."}
        </p>
      ) : null}

      {copyState?.kind === "error" ? (
        <p
          role="alert"
          data-testid="verdict-copy-error"
          className="text-xs text-tone-danger"
        >
          {copyState.message}
        </p>
      ) : null}

      {copyState?.kind === "fallback" ? (
        <div
          data-testid="verdict-copy-fallback-panel"
          className="flex flex-col gap-1.5 rounded-[var(--border-radius-md)] border border-[var(--color-border-outline-variant)]/75 bg-[var(--color-surface-low)] p-2.5"
        >
          <p
            role="status"
            aria-live="polite"
            className="text-xs text-[var(--text-primary-color)]"
          >
            {copyState.reason}
          </p>
          <CleanTextarea
            ref={fallbackRef}
            readOnly
            aria-label="Review text for manual copy"
            data-testid="verdict-copy-fallback"
            rows={5}
            value={copyState.text}
            className="w-full rounded-[var(--border-radius-md)] border border-[var(--color-border-outline-variant)]/75 bg-[var(--island-bg-color)] p-2 font-mono text-xs text-[var(--text-primary-color)] focus:border-[var(--color-primary)] focus:outline-none"
          />
        </div>
      ) : null}
    </>
  );

  if (verdictSubmit?.phase === "fallback") {
    const { attempt } = verdictSubmit;
    const notesDiverged = notes === null || !notesEqual(attempt.notes, notes);
    const connectionDegraded = freshness !== "ready" || connection !== "open";

    return (
      <div data-testid="verdict-form" className="flex flex-col gap-3">
        <div className="flex items-center justify-between gap-2">
          <span className="text-[15px] font-semibold text-[var(--text-primary-color)]">
            Done Reviewing
          </span>
          <button
            type="button"
            data-testid="verdict-back"
            aria-label="Back to notes"
            title="Back to notes"
            onClick={onBack}
            className="inline-flex size-7 items-center justify-center rounded-[var(--border-radius-md)] text-[var(--color-on-surface)]/75 hover:bg-[var(--color-surface-low)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--color-primary)]"
          >
            <svg
              aria-hidden="true"
              viewBox="0 0 16 16"
              fill="none"
              className="size-4"
            >
              <path
                d="M4 4l8 8M12 4l-8 8"
                stroke="currentColor"
                strokeWidth="1.5"
                strokeLinecap="round"
              />
            </svg>
          </button>
        </div>

        <div
          role={verdictSubmit.reason === "uncertain" ? "alert" : "status"}
          aria-live="polite"
          data-testid="verdict-fallback-banner"
          data-reason={verdictSubmit.reason}
          className="flex flex-col gap-1 rounded-[var(--border-radius-md)] border border-tone-warning/40 bg-tone-warning/10 p-2.5 text-xs text-[var(--text-primary-color)]"
        >
          <span className="font-semibold">
            {verdictSubmit.reason === "no_waiter"
              ? "No agent is waiting"
              : "Delivery unknown"}
          </span>
          <span>{verdictSubmit.message}</span>
        </div>

        {notesDiverged || connectionDegraded ? (
          <div
            role="status"
            aria-live="polite"
            data-testid="verdict-divergence-banner"
            className="rounded-[var(--border-radius-md)] border border-tone-info/40 bg-tone-info/10 p-2.5 text-xs text-[var(--text-primary-color)]"
          >
            {notesDiverged
              ? `Live notes changed since this attempt (attempt had ${attempt.notes.length}, live has ${notes?.length ?? 0}). Copy uses your frozen attempt, not the updated server list.`
              : `Live notes connection is ${connection === "closed" ? "closed" : "stale"}. Copy uses the frozen attempt captured before submit.`}
          </div>
        ) : null}

        <div
          data-testid="verdict-attempt-summary"
          className="flex flex-col gap-1.5 rounded-[var(--border-radius-lg)] border border-[var(--color-border-outline-variant)]/60 bg-[var(--color-surface-low)] p-3 text-xs text-[var(--text-primary-color)]"
        >
          <span className="font-medium text-[var(--color-on-surface)]/75">
            Frozen review attempt
          </span>
          <div className="flex items-center gap-2 text-sm font-medium">
            <span
              aria-hidden="true"
              className={`size-2 rounded-full ${VERDICT_DOT_TONE[attempt.verdict]}`}
            />
            <span>{VERDICT_LABELS[attempt.verdict]}</span>
            <span className="ml-auto text-xs font-normal text-[var(--color-on-surface)]/70">
              {attempt.notes.length}{" "}
              {attempt.notes.length === 1 ? "note" : "notes"}
            </span>
          </div>
          {attempt.globalNote ? (
            <p className="whitespace-pre-wrap break-words text-xs text-[var(--color-on-surface)]/85">
              {attempt.globalNote}
            </p>
          ) : null}
        </div>

        {renderCopyFeedback()}

        <div className="flex items-center gap-2">
          <button
            type="button"
            data-testid="verdict-copy-button"
            disabled={!canCopy}
            onClick={handleCopyClick}
            className="h-10 flex-1 whitespace-nowrap rounded-[var(--border-radius-lg)] border border-[var(--color-border-outline-variant)]/60 bg-[var(--island-bg-color)] px-3 text-sm font-medium text-[var(--text-primary-color)] hover:bg-[var(--color-surface-low)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--color-primary)] disabled:cursor-not-allowed disabled:opacity-50"
          >
            Copy for Agent
          </button>
          <button
            type="button"
            data-testid="verdict-try-again-button"
            onClick={onTryAgain}
            className="h-10 flex-1 whitespace-nowrap rounded-[var(--border-radius-lg)] bg-[var(--color-primary)] px-3 text-sm font-medium text-white hover:opacity-95 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--color-primary)]"
          >
            Try again
          </button>
        </div>
      </div>
    );
  }

  return (
    <div data-testid="verdict-form" className="flex flex-col gap-3">
      <div className="flex items-center justify-between gap-2">
        <span className="text-[15px] font-semibold text-[var(--text-primary-color)]">
          Done Reviewing
        </span>
        <button
          type="button"
          data-testid="verdict-back"
          aria-label="Back to notes"
          title="Back to notes"
          onClick={onBack}
          className="inline-flex size-7 items-center justify-center rounded-[var(--border-radius-md)] text-[var(--color-on-surface)]/75 hover:bg-[var(--color-surface-low)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--color-primary)]"
        >
          <svg
            aria-hidden="true"
            viewBox="0 0 16 16"
            fill="none"
            className="size-4"
          >
            <path
              d="M4 4l8 8M12 4l-8 8"
              stroke="currentColor"
              strokeWidth="1.5"
              strokeLinecap="round"
            />
          </svg>
        </button>
      </div>

      {hasNoteDraft ? (
        <div
          role="status"
          data-testid="verdict-unsaved-note-warning"
          className="flex flex-col gap-1.5 rounded-[var(--border-radius-md)] border border-tone-warning/40 bg-tone-warning/10 p-2.5 text-xs text-[var(--text-primary-color)]"
        >
          <span>
            You have an unsaved note draft. It will not be included unless you
            save it first.
          </span>
          <button
            type="button"
            data-testid="verdict-resume-note-draft"
            onClick={onResumeNoteDraft}
            className="self-start font-medium text-[var(--color-primary)] hover:underline"
          >
            Open note draft
          </button>
        </div>
      ) : null}

      {verdictListChangedNotice ? (
        <div
          role="status"
          data-testid="verdict-list-changed-notice"
          className="flex flex-col gap-1 rounded-[var(--border-radius-md)] border border-tone-info/40 bg-tone-info/10 p-2.5 text-xs text-[var(--text-primary-color)]"
        >
          <span>{verdictListChangedNotice}</span>
          <button
            type="button"
            data-testid="verdict-view-notes-link"
            onClick={onBack}
            className="self-start font-medium text-[var(--color-primary)] hover:underline"
          >
            View notes
          </button>
        </div>
      ) : null}

      {isStale && mutation === null ? (
        <div
          role="status"
          data-testid="verdict-stale-warning"
          className="rounded-[var(--border-radius-md)] border border-tone-warning/40 bg-tone-warning/10 p-2.5 text-xs text-[var(--text-primary-color)]"
        >
          Notes may be out of date. Refresh notes to submit, or confirm copying
          the last known review.
        </div>
      ) : null}

      {verdictSubmit?.phase === "error" ? (
        <div
          role="alert"
          data-testid="verdict-submit-error"
          className="rounded-[var(--border-radius-md)] border border-tone-danger/40 bg-tone-danger/10 p-2.5 text-xs text-tone-danger"
        >
          {verdictSubmit.message}
        </div>
      ) : null}

      <div className="relative flex items-center">
        <span
          aria-hidden="true"
          data-testid="verdict-dot"
          className={`pointer-events-none absolute left-3 size-2 rounded-full ${
            draft.verdict !== null
              ? VERDICT_DOT_TONE[draft.verdict]
              : "bg-[var(--color-border-outline-variant)]"
          }`}
        />
        <select
          required
          aria-label="Verdict"
          data-testid="verdict-select"
          disabled={isSending}
          value={draft.verdict ?? ""}
          onChange={(event) =>
            onChangeVerdict(parseVerdictValue(event.target.value))
          }
          className="h-10 w-full appearance-none rounded-[var(--border-radius-lg)] border border-[var(--color-border-outline-variant)]/75 bg-[var(--island-bg-color)] pr-8 pl-7 text-sm font-medium text-[var(--text-primary-color)] focus:border-[var(--color-primary)] focus:ring-1 focus:ring-[var(--color-primary)] focus:outline-none disabled:opacity-60"
        >
          <option value="">Choose a verdict</option>
          <option value="approved">Approved</option>
          <option value="approved_with_notes">Approved with notes</option>
          <option value="changes_requested">Changes requested</option>
        </select>
        <svg
          aria-hidden="true"
          viewBox="0 0 16 16"
          fill="none"
          className="pointer-events-none absolute right-3 size-4 text-[var(--color-on-surface)]/70"
        >
          <path
            d="M4.5 6.5 8 10l3.5-3.5"
            stroke="currentColor"
            strokeWidth="1.5"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      </div>

      <div className="flex flex-col gap-1.5">
        <label
          htmlFor={globalNoteId}
          className="text-xs font-medium text-[var(--color-on-surface)]/80"
        >
          Global note (optional)
        </label>
        <CleanTextarea
          id={globalNoteId}
          data-testid="verdict-global-note"
          rows={3}
          disabled={isSending}
          value={draft.globalNote}
          onChange={(event) => onChangeGlobalNote(event.target.value)}
          placeholder="Optional summary for the agent..."
          className="w-full rounded-[var(--border-radius-lg)] border border-[var(--color-border-outline-variant)]/75 bg-[var(--island-bg-color)] p-3 text-[15px] text-[var(--text-primary-color)] focus:border-[var(--color-primary)] focus:ring-1 focus:ring-[var(--color-primary)] focus:outline-none disabled:opacity-60"
        />
      </div>

      {unavailableReason ? (
        <p
          data-testid="verdict-unavailable-reason"
          className="text-xs text-[var(--color-on-surface)]/75"
        >
          {unavailableReason}
        </p>
      ) : null}

      {renderCopyFeedback()}

      <div className="flex items-center gap-2">
        <button
          type="button"
          data-testid="verdict-copy-button"
          disabled={!canCopy}
          onClick={handleCopyClick}
          className="h-10 flex-1 whitespace-nowrap rounded-[var(--border-radius-lg)] border border-[var(--color-border-outline-variant)]/60 bg-[var(--island-bg-color)] px-3 text-sm font-medium text-[var(--text-primary-color)] hover:bg-[var(--color-surface-low)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--color-primary)] disabled:cursor-not-allowed disabled:opacity-50"
        >
          {isStale ? "Copy stale review" : "Copy for Agent"}
        </button>
        <button
          type="button"
          data-testid="verdict-submit-button"
          disabled={!canSubmit}
          onClick={onSubmit}
          className="h-10 flex-1 whitespace-nowrap rounded-[var(--border-radius-lg)] bg-[var(--color-primary)] px-3 text-sm font-medium text-white hover:opacity-95 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--color-primary)] disabled:cursor-not-allowed disabled:opacity-50"
        >
          {isSending ? "Submitting..." : "Submit review"}
        </button>
      </div>
    </div>
  );
}

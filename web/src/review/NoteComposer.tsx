import type { FormEvent, ReactElement } from "react";
import { useEffect, useRef } from "react";
import { CleanTextarea } from "@/review/CleanTextarea";
import { TargetChipList } from "@/review/TargetChip";
import type {
  MutationNotice,
  NoteComposerDraft,
  TargetLabel,
} from "@/review/types";

interface NoteComposerProps {
  readonly draft: NoteComposerDraft;
  readonly targetLabels: ReadonlyMap<string, TargetLabel>;
  readonly focusTick: number;
  readonly canSubmit: boolean;
  readonly saving: boolean;
  readonly blockedReason: string | null;
  readonly mutationNotice: MutationNotice | null;
  readonly onBack: () => void;
  readonly onCancel: () => void;
  readonly onChangeBody: (body: string) => void;
  readonly onSubmit: () => void;
}

export function NoteComposer({
  draft,
  targetLabels,
  focusTick,
  canSubmit,
  saving,
  blockedReason,
  mutationNotice,
  onBack,
  onCancel,
  onChangeBody,
  onSubmit,
}: NoteComposerProps): ReactElement {
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);

  useEffect(() => {
    if (focusTick > 0) {
      textareaRef.current?.focus();
    }
  }, [focusTick]);

  const handleSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    onSubmit();
  };

  const hasPendingMissing =
    draft.pendingMissingIds !== null && draft.pendingMissingIds.length > 0;
  const pinnedLabel =
    draft.elementIds.length === 1
      ? "1 pinned element"
      : `${draft.elementIds.length} pinned elements`;

  return (
    <form
      data-testid="note-composer"
      onSubmit={handleSubmit}
      className="flex flex-col gap-3"
    >
      <div className="flex items-center justify-between gap-2">
        <span className="text-[15px] font-semibold text-[var(--text-primary-color)]">
          Add a note
        </span>
        <button
          type="button"
          data-testid="note-composer-back"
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
        data-testid="note-composer-targets"
        className="flex flex-wrap items-center gap-2"
      >
        <TargetChipList
          elementIds={draft.elementIds}
          targetLabels={targetLabels}
        />
        <span className="text-xs text-[var(--color-on-surface)]/70">
          {pinnedLabel}
        </span>
      </div>

      {hasPendingMissing ? (
        <div
          role="alert"
          data-testid="note-composer-missing-warning"
          className="rounded-[var(--border-radius-md)] border border-tone-warning/40 bg-tone-warning/10 p-2.5 text-xs text-[var(--text-primary-color)]"
        >
          Missing target{draft.pendingMissingIds.length === 1 ? "" : "s"}:{" "}
          {draft.pendingMissingIds.join(", ")}. Confirm to save anyway.
        </div>
      ) : null}

      <CleanTextarea
        ref={textareaRef}
        aria-label="Note"
        data-testid="note-composer-input"
        rows={4}
        value={draft.body}
        disabled={saving}
        onChange={(event) => onChangeBody(event.target.value)}
        placeholder="Describe what to change or verify..."
        className="w-full rounded-[var(--border-radius-lg)] border border-[var(--color-border-outline-variant)]/75 bg-[var(--island-bg-color)] p-3 text-[15px] text-[var(--text-primary-color)] focus:border-[var(--color-primary)] focus:ring-1 focus:ring-[var(--color-primary)] focus:outline-none disabled:opacity-60"
      />

      {draft.validationError ? (
        <p
          role="alert"
          data-testid="note-composer-validation"
          className="text-xs text-tone-danger"
        >
          {draft.validationError}
        </p>
      ) : null}

      {blockedReason ? (
        <p
          data-testid="note-composer-blocked"
          className="text-xs text-[var(--color-on-surface)]/70"
        >
          {blockedReason}
        </p>
      ) : null}

      {mutationNotice && mutationNotice.tone === "danger" ? (
        <p
          role="alert"
          data-testid="note-composer-error"
          className="text-xs text-tone-danger"
        >
          {mutationNotice.message}
        </p>
      ) : null}

      <div className="flex items-center justify-end gap-2">
        <button
          type="button"
          data-testid="note-composer-cancel"
          disabled={saving}
          onClick={onCancel}
          className="h-9 rounded-[var(--border-radius-lg)] border border-[var(--color-border-outline-variant)]/60 bg-[var(--island-bg-color)] px-3.5 text-sm font-medium text-[var(--text-primary-color)] hover:bg-[var(--color-surface-low)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--color-primary)] disabled:cursor-not-allowed disabled:opacity-50"
        >
          Cancel
        </button>
        <button
          type="submit"
          data-testid="note-composer-save"
          disabled={!canSubmit || saving}
          className="h-9 rounded-[var(--border-radius-lg)] bg-[var(--color-primary)] px-4 text-sm font-medium text-white hover:opacity-95 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--color-primary)] disabled:cursor-not-allowed disabled:opacity-50"
        >
          {saving
            ? "Saving..."
            : hasPendingMissing
              ? "Save anyway"
              : "Save Note"}
        </button>
      </div>
    </form>
  );
}

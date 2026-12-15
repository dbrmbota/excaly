import { Sidebar, useDevice } from "@excalidraw/excalidraw";
import type { ReactElement } from "react";
import { useEffect, useState, useSyncExternalStore } from "react";
import { NOTES_SIDEBAR_NAME } from "@/review/canvas";
import { NoteComposer } from "@/review/NoteComposer";
import type { ReviewStore } from "@/review/store";
import { TargetChipList } from "@/review/TargetChip";
import type { Note, TargetLabel } from "@/review/types";
import { VerdictForm } from "@/review/VerdictForm";

interface ReviewSidebarProps {
  readonly store: ReviewStore;
}

export function ReviewSidebar({ store }: ReviewSidebarProps): ReactElement {
  const device = useDevice();
  const [dockPreference, setDockPreference] = useState(true);
  const canDock = !device.editor.isMobile && device.editor.canFitSidebar;
  const docked = canDock && dockPreference;

  return (
    <>
      <ReviewFocusLiveRegion store={store} />
      <Sidebar
        name={NOTES_SIDEBAR_NAME}
        docked={docked}
        onDock={canDock ? setDockPreference : undefined}
        className="excaly-notes-sidebar"
      >
        <ReviewSidebarHeader store={store} />
        <ReviewSidebarBody store={store} isMobile={device.editor.isMobile} />
      </Sidebar>
    </>
  );
}

function ReviewFocusLiveRegion({
  store,
}: {
  readonly store: ReviewStore;
}): ReactElement {
  const snapshot = useSyncExternalStore(store.subscribe, store.getSnapshot);
  return (
    <div
      role="status"
      aria-live="polite"
      aria-atomic="true"
      data-testid="notes-focus-announcement"
      className="sr-only"
    >
      {snapshot.focusNotice?.message ?? ""}
    </div>
  );
}

function ReviewSidebarHeader({
  store,
}: {
  readonly store: ReviewStore;
}): ReactElement {
  const snapshot = useSyncExternalStore(store.subscribe, store.getSnapshot);
  const count = snapshot.notes === null ? null : snapshot.notes.length;

  return (
    <Sidebar.Header>
      <div className="flex min-w-0 items-center text-[17px] font-semibold text-[var(--text-primary-color)]">
        <span>Notes</span>
        {count !== null ? (
          <span className="ml-1">
            (<span data-testid="notes-sidebar-count">{count}</span>)
          </span>
        ) : null}
      </div>
    </Sidebar.Header>
  );
}

function ReviewSidebarBody({
  store,
  isMobile,
}: {
  readonly store: ReviewStore;
  readonly isMobile: boolean;
}): ReactElement {
  const snapshot = useSyncExternalStore(store.subscribe, store.getSnapshot);

  useEffect(() => {
    store.refreshTargets();
    return () => {
      store.cancelDelete();
    };
  }, [store]);

  const canRefresh =
    snapshot.connection === "open" &&
    !snapshot.refreshing &&
    snapshot.mutation?.phase !== "pending";
  const canMutate =
    snapshot.freshness === "ready" &&
    snapshot.connection === "open" &&
    snapshot.mutation === null;
  const isAdding =
    snapshot.mutation?.phase === "pending" && snapshot.mutation.kind === "add";
  const canOpenCompose =
    snapshot.noteDraft !== null || snapshot.selectedIds.length > 0;
  const hasVerdictDraft =
    snapshot.verdictDraft.verdict !== null ||
    snapshot.verdictDraft.globalNote.length > 0;
  const blockedComposeReason =
    snapshot.freshness !== "ready" || snapshot.connection !== "open"
      ? "Saving is unavailable until notes finish syncing."
      : snapshot.mutation !== null && !isAdding
        ? "Finish or refresh the current notes update before saving."
        : null;

  return (
    <div
      data-testid="notes-sidebar-body"
      className="flex min-h-0 flex-1 flex-col gap-3.5 overflow-y-auto p-3.5 text-sm text-[var(--text-primary-color)]"
    >
      {snapshot.freshness === "stale" ? (
        <div
          role="status"
          aria-live="polite"
          data-testid="notes-stale-banner"
          className="flex flex-col gap-2 rounded-[var(--border-radius-md)] border border-tone-warning/40 bg-tone-warning/10 p-2.5 text-xs text-[var(--text-primary-color)]"
        >
          <span>{snapshot.error ?? "Notes may be out of date."}</span>
          {snapshot.connection === "open" ? (
            <RefreshNotesButton
              refreshing={snapshot.refreshing}
              disabled={!canRefresh}
              onClick={() => {
                void store.refresh();
              }}
            />
          ) : null}
        </div>
      ) : null}

      {snapshot.mutation && snapshot.mutation.phase !== "pending" ? (
        <div
          role="status"
          aria-live="polite"
          data-testid={
            snapshot.mutation.phase === "reconcile"
              ? "notes-reconcile-banner"
              : "notes-updating-banner"
          }
          className="flex flex-col gap-2 rounded-[var(--border-radius-md)] border border-tone-warning/40 bg-tone-warning/10 p-2.5 text-xs text-[var(--text-primary-color)]"
        >
          <span>{snapshot.mutation.message}</span>
          {snapshot.connection === "open" ? (
            <RefreshNotesButton
              refreshing={snapshot.refreshing}
              disabled={!canRefresh}
              onClick={() => {
                void store.refresh();
              }}
            />
          ) : null}
        </div>
      ) : null}

      {snapshot.mode === "compose" && snapshot.noteDraft !== null ? (
        <NoteComposer
          draft={snapshot.noteDraft}
          targetLabels={snapshot.targetLabels}
          focusTick={snapshot.composeFocusTick}
          canSubmit={canMutate}
          saving={isAdding}
          blockedReason={blockedComposeReason}
          mutationNotice={snapshot.mutationNotice}
          onBack={() => store.backToList()}
          onCancel={() => store.cancelCompose()}
          onChangeBody={(body) => store.updateNoteBody(body)}
          onSubmit={() => {
            void store.submitNoteDraft();
          }}
        />
      ) : snapshot.mode === "verdict" ? (
        <VerdictForm
          draft={snapshot.verdictDraft}
          notes={snapshot.notes}
          freshness={snapshot.freshness}
          connection={snapshot.connection}
          mutation={snapshot.mutation}
          verdictSubmit={snapshot.verdictSubmit}
          verdictListChangedNotice={snapshot.verdictListChangedNotice}
          hasNoteDraft={snapshot.noteDraft !== null}
          onBack={() => store.backToList()}
          onResumeNoteDraft={() => store.startCompose()}
          onChangeVerdict={(verdict) => store.updateVerdict(verdict)}
          onChangeGlobalNote={(globalNote) =>
            store.updateGlobalNote(globalNote)
          }
          onPrepareCopy={(copyOptions) => store.prepareCopy(copyOptions)}
          onSubmit={() => {
            void store.submitReview();
          }}
          onTryAgain={() => store.retryVerdict()}
        />
      ) : (
        <>
          <div className="flex flex-col gap-1.5">
            <div className="flex items-center gap-2">
              <button
                type="button"
                data-testid="notes-add-button"
                aria-keyshortcuts="N"
                disabled={!canOpenCompose}
                onClick={() => store.startCompose()}
                className="inline-flex h-10 flex-1 items-center justify-center gap-1.5 whitespace-nowrap rounded-[var(--border-radius-lg)] border border-[var(--color-border-outline-variant)]/60 bg-[var(--island-bg-color)] px-2.5 text-sm font-medium text-[var(--text-primary-color)] hover:bg-[var(--color-surface-low)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--color-primary)] disabled:cursor-not-allowed disabled:opacity-50"
              >
                <svg
                  aria-hidden="true"
                  viewBox="0 0 16 16"
                  fill="none"
                  className="size-4 shrink-0"
                >
                  <path
                    d="M8 3.5v9M3.5 8h9"
                    stroke="currentColor"
                    strokeWidth="1.5"
                    strokeLinecap="round"
                  />
                </svg>
                <span>
                  {snapshot.noteDraft !== null ? "Resume Note" : "Add Note"}
                </span>
                <kbd className="rounded-[var(--border-radius-md)] border border-[var(--color-border-outline-variant)]/75 bg-[var(--color-surface-low)] px-1.5 py-0.5 font-mono text-xs leading-none text-[var(--color-on-surface)]/75">
                  N
                </kbd>
              </button>
              <button
                type="button"
                data-testid="notes-done-reviewing-button"
                onClick={() => store.startVerdict()}
                className="inline-flex h-10 flex-1 items-center justify-center whitespace-nowrap rounded-[var(--border-radius-lg)] bg-[var(--color-primary)] px-2.5 text-sm font-medium text-white hover:opacity-95 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--color-primary)]"
              >
                Done Reviewing
              </button>
            </div>
            {hasVerdictDraft ? (
              <button
                type="button"
                data-testid="notes-resume-verdict-button"
                onClick={() => store.startVerdict()}
                className="self-start text-xs font-medium text-[var(--color-primary)] hover:underline"
              >
                Resume review draft
              </button>
            ) : null}
            {!canOpenCompose ? (
              <p
                data-testid="notes-add-hint"
                className="text-xs text-[var(--color-on-surface)]/70"
              >
                Select one or more elements on the canvas to add a note.
              </p>
            ) : null}
          </div>

          {snapshot.notes === null ? (
            snapshot.freshness === "loading" ? (
              <p
                role="status"
                aria-live="polite"
                data-testid="notes-loading"
                className="text-xs text-[var(--color-on-surface)]/70"
              >
                Loading notes...
              </p>
            ) : (
              <div
                role="alert"
                data-testid="notes-error"
                className="flex flex-col gap-2 rounded-[var(--border-radius-md)] border border-tone-danger/40 bg-tone-danger/10 p-2.5 text-xs text-tone-danger"
              >
                <span>{snapshot.error ?? "Notes unavailable"}</span>
                {snapshot.connection === "open" ? (
                  <RefreshNotesButton
                    refreshing={snapshot.refreshing}
                    disabled={!canRefresh}
                    onClick={() => {
                      void store.refresh();
                    }}
                  />
                ) : null}
              </div>
            )
          ) : (
            <>
              {snapshot.mutationNotice ? (
                <div
                  role={
                    snapshot.mutationNotice.tone === "danger"
                      ? "alert"
                      : "status"
                  }
                  aria-live="polite"
                  data-testid="notes-mutation-notice"
                  data-tone={snapshot.mutationNotice.tone}
                  className={`rounded-[var(--border-radius-md)] border p-2.5 text-xs ${
                    snapshot.mutationNotice.tone === "danger"
                      ? "border-tone-danger/40 bg-tone-danger/10 text-tone-danger"
                      : snapshot.mutationNotice.tone === "warning"
                        ? "border-tone-warning/40 bg-tone-warning/10 text-[var(--text-primary-color)]"
                        : "border-[var(--default-border-color)] bg-[var(--color-surface-low)] text-[var(--text-primary-color)]"
                  }`}
                >
                  {snapshot.mutationNotice.message}
                </div>
              ) : null}
              {snapshot.focusNotice ? (
                <div
                  data-testid="notes-focus-notice"
                  data-kind={snapshot.focusNotice.kind}
                  className="rounded-[var(--border-radius-md)] border border-tone-warning/40 bg-tone-warning/10 p-2.5 text-xs text-[var(--text-primary-color)]"
                >
                  {snapshot.focusNotice.message}
                </div>
              ) : null}
              {snapshot.notes.length === 0 ? (
                <div
                  data-testid="notes-empty"
                  className="flex flex-1 flex-col items-center justify-center px-3 text-center"
                >
                  <div className="mb-4 flex size-12 items-center justify-center rounded-2xl border border-[var(--default-border-color)] bg-[var(--color-surface-low)] text-[var(--color-primary)]">
                    <svg
                      aria-hidden="true"
                      viewBox="0 0 24 24"
                      fill="none"
                      className="size-6"
                    >
                      <path
                        d="M4.5 6.5A3 3 0 0 1 7.5 3.5h9a3 3 0 0 1 3 3v7a3 3 0 0 1-3 3h-6.2L5.5 20.5v-4.2a3 3 0 0 1-1-2.3v-7.5Z"
                        stroke="currentColor"
                        strokeWidth="1.5"
                        strokeLinecap="round"
                        strokeLinejoin="round"
                      />
                      <path
                        d="M8.5 8.5h7M8.5 12h4.5"
                        stroke="currentColor"
                        strokeWidth="1.5"
                        strokeLinecap="round"
                      />
                    </svg>
                  </div>
                  <p className="mb-2 text-lg font-bold text-[var(--color-primary)]">
                    No notes yet...
                  </p>
                  <p className="max-w-[26ch] text-sm leading-normal text-[var(--color-on-surface)]/75">
                    Notes on your diagram will appear here.
                  </p>
                </div>
              ) : (
                <>
                  <ul
                    data-testid="notes-list"
                    className="flex flex-col gap-2.5"
                  >
                    {snapshot.notes.map((note) => {
                      const isDeleting =
                        snapshot.mutation?.phase === "pending" &&
                        snapshot.mutation.kind === "delete" &&
                        snapshot.mutation.noteId === note.id;
                      return (
                        <NoteRow
                          key={note.id}
                          note={note}
                          targetLabels={snapshot.targetLabels}
                          active={snapshot.focusedNote?.noteId === note.id}
                          canMutate={canMutate}
                          confirmingDelete={
                            snapshot.confirmingDeleteId === note.id
                          }
                          deleting={isDeleting}
                          onFocus={() =>
                            store.focusNote(note.id, { closeOverlay: isMobile })
                          }
                          onRequestDelete={() => store.requestDelete(note.id)}
                          onCancelDelete={() => store.cancelDelete()}
                          onConfirmDelete={() => {
                            void store.confirmDelete(note.id);
                          }}
                        />
                      );
                    })}
                  </ul>
                  <p
                    data-testid="notes-list-hint"
                    className="text-sm text-[var(--color-on-surface)]/75"
                  >
                    Select a note to find its elements.
                  </p>
                </>
              )}
            </>
          )}
        </>
      )}
    </div>
  );
}

function RefreshNotesButton({
  refreshing,
  disabled,
  onClick,
}: {
  readonly refreshing: boolean;
  readonly disabled: boolean;
  readonly onClick: () => void;
}): ReactElement {
  return (
    <button
      type="button"
      data-testid="notes-refresh-button"
      disabled={disabled}
      onClick={onClick}
      className="self-start rounded-[var(--border-radius-md)] border border-[var(--default-border-color)] bg-[var(--island-bg-color)] px-2.5 py-1 text-xs font-medium text-[var(--text-primary-color)] hover:bg-[var(--color-surface-low)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--color-primary)] disabled:cursor-not-allowed disabled:opacity-50"
    >
      {refreshing ? "Refreshing..." : "Refresh notes"}
    </button>
  );
}

function NoteRow({
  note,
  targetLabels,
  active,
  canMutate,
  confirmingDelete,
  deleting,
  onFocus,
  onRequestDelete,
  onCancelDelete,
  onConfirmDelete,
}: {
  readonly note: Note;
  readonly targetLabels: ReadonlyMap<string, TargetLabel>;
  readonly active: boolean;
  readonly canMutate: boolean;
  readonly confirmingDelete: boolean;
  readonly deleting: boolean;
  readonly onFocus: () => void;
  readonly onRequestDelete: () => void;
  readonly onCancelDelete: () => void;
  readonly onConfirmDelete: () => void;
}): ReactElement {
  const focusLabel =
    note.elementIds.length === 1
      ? "Focus element"
      : `Focus ${note.elementIds.length} elements`;

  return (
    <li
      data-testid="note-card"
      data-note-id={note.id}
      data-active={String(active)}
      className={`relative rounded-[var(--border-radius-lg)] transition-colors ${
        active
          ? "border border-[var(--color-surface-primary-container)] bg-[var(--color-surface-primary-container)] text-[var(--color-on-primary-container)]"
          : "border border-[var(--color-border-outline-variant)]/60 bg-[var(--island-bg-color)] text-[var(--text-primary-color)]"
      }`}
    >
      <button
        type="button"
        onClick={onFocus}
        data-testid="note-focus-button"
        aria-pressed={active}
        className="flex w-full cursor-pointer flex-col gap-2.5 rounded-[var(--border-radius-lg)] p-3.5 text-left focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--color-primary)]"
      >
        <div className="flex flex-wrap gap-1.5 pr-8">
          <TargetChipList
            elementIds={note.elementIds}
            targetLabels={targetLabels}
          />
        </div>
        <p
          className={`text-[15px] leading-snug whitespace-pre-wrap break-words ${
            active
              ? "text-[var(--color-on-primary-container)]"
              : "text-[var(--text-primary-color)]"
          }`}
        >
          {note.body}
        </p>
        <div className="flex items-center text-[13px] font-medium">
          {active ? (
            <span
              data-testid="note-active-indicator"
              className="inline-flex items-center gap-1.5 text-[var(--color-on-primary-container)]"
            >
              <svg
                aria-hidden="true"
                viewBox="0 0 16 16"
                fill="none"
                className="size-3.5 shrink-0"
              >
                <path
                  d="M3.5 8.5 6.5 11.5 12.5 5"
                  stroke="currentColor"
                  strokeWidth="1.75"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                />
              </svg>
              <span>In view</span>
            </span>
          ) : (
            <span className="text-[var(--color-primary)]">{focusLabel}</span>
          )}
        </div>
      </button>

      {!confirmingDelete ? (
        <button
          type="button"
          data-testid="note-delete-button"
          aria-label={deleting ? "Deleting note..." : "Delete note"}
          title={deleting ? "Deleting..." : "Delete note"}
          disabled={!canMutate || deleting}
          onClick={onRequestDelete}
          className={`absolute top-2.5 right-2.5 inline-flex size-7 items-center justify-center rounded-[var(--border-radius-md)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--color-primary)] disabled:cursor-not-allowed disabled:opacity-45 ${
            active
              ? "text-[var(--color-on-primary-container)] hover:bg-black/10"
              : "text-[var(--color-on-surface)]/55 hover:bg-[var(--color-surface-low)] hover:text-tone-danger"
          }`}
        >
          <svg
            aria-hidden="true"
            viewBox="0 0 16 16"
            fill="none"
            className="size-4"
          >
            <path
              d="M3.25 4.25h9.5M6.25 4.25V3a.75.75 0 0 1 .75-.75h2a.75.75 0 0 1 .75.75v1.25M5.25 6.5v5M8 6.5v5M10.75 6.5v5M4.25 4.25l.5 8.5a1 1 0 0 0 1 .95h4.5a1 1 0 0 0 1-.95l.5-8.5"
              stroke="currentColor"
              strokeWidth="1.35"
              strokeLinecap="round"
              strokeLinejoin="round"
            />
          </svg>
        </button>
      ) : null}

      {confirmingDelete ? (
        <div
          data-testid="note-delete-confirm-panel"
          className="flex items-center justify-between gap-2 border-t border-[var(--default-border-color)]/50 px-3.5 py-2 text-xs"
        >
          <span className="font-medium">Delete this note?</span>
          <div className="flex items-center gap-1.5">
            <button
              type="button"
              data-testid="note-delete-confirm"
              onClick={onConfirmDelete}
              className="rounded-[var(--border-radius-md)] bg-tone-danger px-2.5 py-1 text-xs font-medium text-white focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--color-primary)]"
            >
              Delete
            </button>
            <button
              type="button"
              data-testid="note-delete-cancel"
              onClick={onCancelDelete}
              className="rounded-[var(--border-radius-md)] border border-[var(--default-border-color)] bg-[var(--island-bg-color)] px-2.5 py-1 text-xs font-medium text-[var(--text-primary-color)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--color-primary)]"
            >
              Cancel
            </button>
          </div>
        </div>
      ) : null}
    </li>
  );
}

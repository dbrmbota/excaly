import { getSceneVersion, hashElementsVersion } from "@excalidraw/excalidraw";
import type { ExcalidrawElement } from "@excalidraw/excalidraw/element/types";
import type { AppState } from "@excalidraw/excalidraw/types";
import type { NotesReceiver } from "@/events/stream";
import { ReviewApiError } from "@/review/api";
import { extractSelectedIds, type ReviewCanvasAdapter } from "@/review/canvas";
import { formatReviewForClipboard } from "@/review/clipboard";
import { decodeNotesFrame } from "@/review/decode";
import type {
  Attempt,
  FocusedNoteState,
  FocusNotice,
  MutationNotice,
  MutationState,
  Note,
  NoteComposerDraft,
  ReviewApi,
  ReviewCanvas,
  ReviewDraft,
  ReviewSnapshot,
  TargetLabel,
  Verdict,
  VerdictSubmitState,
} from "@/review/types";

export interface ReviewStoreOptions {
  readonly api?: Partial<ReviewApi>;
  readonly canvas?: Pick<
    ReviewCanvasAdapter,
    "describe" | "focus" | "setNotesOpen" | "selectedIds" | "showSelectionHint"
  >;
}

export type PrepareCopyResult =
  | { readonly ok: true; readonly text: string; readonly stale: boolean }
  | { readonly ok: false; readonly reason: string };

export interface ReviewStore extends NotesReceiver {
  subscribe(listener: () => void): () => void;
  getSnapshot(): ReviewSnapshot;
  refresh(): Promise<boolean>;
  startCompose(options?: { readonly fromShortcut?: boolean }): boolean;
  startVerdict(): void;
  backToList(): void;
  cancelCompose(): void;
  cancelVerdict(): void;
  updateNoteBody(body: string): void;
  updateVerdict(verdict: Verdict | null): void;
  updateGlobalNote(globalNote: string): void;
  prepareCopy(options?: { readonly allowStale?: boolean }): PrepareCopyResult;
  submitReview(): Promise<boolean>;
  retryVerdict(): void;
  submitNoteDraft(): Promise<boolean>;
  requestDelete(noteId: string): void;
  cancelDelete(): void;
  confirmDelete(noteId: string): Promise<boolean>;
  clearMutationNotice(): void;
  syncScene(
    elements: readonly ExcalidrawElement[],
    appState: Pick<AppState, "selectedElementIds">,
  ): void;
  refreshTargets(): void;
  focusNote(
    noteId: string,
    options?: { readonly closeOverlay?: boolean },
  ): void;
  activate(): void;
  deactivate(): void;
  dispose(): void;
}

const CLOSED_ERROR =
  "Connection closed. Reload the page to reconnect (unsaved drafts will be lost).";
const RECONNECTING_ERROR = "Connection lost. Reconnecting...";
const INVALID_FRAME_ERROR = "Received invalid notes snapshot.";

const EMPTY_VERDICT_DRAFT: ReviewDraft = {
  verdict: null,
  globalNote: "",
};

function stringArraysEqual(
  a: readonly string[],
  b: readonly string[],
): boolean {
  if (a === b) {
    return true;
  }
  if (a.length !== b.length) {
    return false;
  }
  for (let i = 0; i < a.length; i += 1) {
    if (a[i] !== b[i]) {
      return false;
    }
  }
  return true;
}

function nullableStringArraysEqual(
  a: readonly string[] | null,
  b: readonly string[] | null,
): boolean {
  if (a === b) {
    return true;
  }
  if (a === null || b === null) {
    return false;
  }
  return stringArraysEqual(a, b);
}

function sameIdSet(a: readonly string[], b: readonly string[]): boolean {
  if (a.length !== b.length) {
    return false;
  }
  const setA = new Set(a);
  if (setA.size !== b.length) {
    return false;
  }
  for (const id of b) {
    if (!setA.has(id)) {
      return false;
    }
  }
  return true;
}

export function notesEqual(
  a: readonly Note[] | null,
  b: readonly Note[] | null,
): boolean {
  if (a === b) {
    return true;
  }
  if (a === null || b === null || a.length !== b.length) {
    return false;
  }
  for (let i = 0; i < a.length; i += 1) {
    const na = a[i];
    const nb = b[i];
    if (
      na.id !== nb.id ||
      na.body !== nb.body ||
      na.createdAt !== nb.createdAt ||
      !stringArraysEqual(na.elementIds, nb.elementIds)
    ) {
      return false;
    }
  }
  return true;
}

function targetLabelsEqual(
  a: ReadonlyMap<string, TargetLabel>,
  b: ReadonlyMap<string, TargetLabel>,
): boolean {
  if (a === b) {
    return true;
  }
  if (a.size !== b.size) {
    return false;
  }
  for (const [key, valA] of a) {
    const valB = b.get(key);
    if (!valB || valA.type !== valB.type || valA.label !== valB.label) {
      return false;
    }
  }
  return true;
}

function focusedNoteEqual(
  a: FocusedNoteState | null,
  b: FocusedNoteState | null,
): boolean {
  if (a === b) {
    return true;
  }
  if (a === null || b === null) {
    return false;
  }
  return a.noteId === b.noteId && stringArraysEqual(a.targetIds, b.targetIds);
}

function focusNoticeEqual(
  a: FocusNotice | null,
  b: FocusNotice | null,
): boolean {
  if (a === b) {
    return true;
  }
  if (a === null || b === null) {
    return false;
  }
  return a.kind === b.kind && a.noteId === b.noteId && a.message === b.message;
}

function noteDraftEqual(
  a: NoteComposerDraft | null,
  b: NoteComposerDraft | null,
): boolean {
  if (a === b) {
    return true;
  }
  if (a === null || b === null) {
    return false;
  }
  return (
    a.body === b.body &&
    a.validationError === b.validationError &&
    stringArraysEqual(a.elementIds, b.elementIds) &&
    nullableStringArraysEqual(a.pendingMissingIds, b.pendingMissingIds)
  );
}

function verdictDraftEqual(a: ReviewDraft, b: ReviewDraft): boolean {
  return a.verdict === b.verdict && a.globalNote === b.globalNote;
}

function attemptsEqual(a: Attempt, b: Attempt): boolean {
  return (
    a.verdict === b.verdict &&
    a.globalNote === b.globalNote &&
    notesEqual(a.notes, b.notes)
  );
}

function verdictSubmitEqual(
  a: VerdictSubmitState | null,
  b: VerdictSubmitState | null,
): boolean {
  if (a === b) {
    return true;
  }
  if (a === null || b === null || a.phase !== b.phase) {
    return false;
  }
  if (a.phase === "error" && b.phase === "error") {
    return a.message === b.message;
  }
  if (a.phase === "sending" && b.phase === "sending") {
    return attemptsEqual(a.attempt, b.attempt);
  }
  if (a.phase === "fallback" && b.phase === "fallback") {
    return (
      a.reason === b.reason &&
      a.message === b.message &&
      attemptsEqual(a.attempt, b.attempt)
    );
  }
  return false;
}

function mutationEqual(
  a: MutationState | null,
  b: MutationState | null,
): boolean {
  if (a === b) {
    return true;
  }
  if (a === null || b === null) {
    return false;
  }
  if (a.phase !== b.phase || a.kind !== b.kind) {
    return false;
  }
  if (a.phase === "pending" && b.phase === "pending") {
    if (a.kind === "delete" && b.kind === "delete") {
      return a.noteId === b.noteId;
    }
    return true;
  }
  if (a.phase === "updating" && b.phase === "updating") {
    return a.noteId === b.noteId && a.message === b.message;
  }
  if (a.phase === "reconcile" && b.phase === "reconcile") {
    if (a.kind === "delete" && b.kind === "delete") {
      return a.noteId === b.noteId && a.message === b.message;
    }
    if (a.kind === "add" && b.kind === "add") {
      return a.message === b.message;
    }
  }
  return false;
}

function mutationNoticeEqual(
  a: MutationNotice | null,
  b: MutationNotice | null,
): boolean {
  if (a === b) {
    return true;
  }
  if (a === null || b === null) {
    return false;
  }
  return a.tone === b.tone && a.message === b.message;
}

function collectRelevantIds(
  notes: readonly Note[] | null,
  draft: NoteComposerDraft | null,
): readonly string[] {
  const seen = new Set<string>();
  const ids: string[] = [];
  if (notes) {
    for (const note of notes) {
      for (const id of note.elementIds) {
        if (!seen.has(id)) {
          seen.add(id);
          ids.push(id);
        }
      }
    }
  }
  if (draft) {
    for (const id of draft.elementIds) {
      if (!seen.has(id)) {
        seen.add(id);
        ids.push(id);
      }
    }
  }
  return ids;
}

function hasNote(notes: readonly Note[] | null, noteId: string): boolean {
  return notes?.some((note) => note.id === noteId) ?? false;
}

export function createReviewStore(
  options: ReviewStoreOptions = {},
): ReviewStore {
  const api = options.api;
  const canvas:
    | (Pick<
        ReviewCanvas,
        | "describe"
        | "focus"
        | "setNotesOpen"
        | "selectedIds"
        | "showSelectionHint"
      > &
        Pick<ReviewCanvasAdapter, "describe">)
    | undefined = options.canvas;
  const listeners = new Set<() => void>();

  let snapshot: ReviewSnapshot = {
    notes: null,
    freshness: "loading",
    connection: "connecting",
    error: null,
    refreshing: false,
    selectedIds: [],
    targetLabels: new Map(),
    focusedNote: null,
    focusNotice: null,
    confirmingDeleteId: null,
    mode: "list",
    noteDraft: null,
    verdictDraft: EMPTY_VERDICT_DRAFT,
    verdictSubmit: null,
    verdictListChangedNotice: null,
    composeFocusTick: 0,
    mutation: null,
    mutationNotice: null,
  };

  let active = true;
  let disposed = false;
  let connectionEpoch = 0;
  let notesSeq = 0;
  let refreshSeq = 0;
  let operationEpoch = 0;
  let refreshController: AbortController | null = null;
  let mutationController: AbortController | null = null;
  let lastSceneStamp: {
    readonly length: number;
    readonly version: number;
    readonly hash: number;
  } | null = null;

  function abortRefresh(): void {
    refreshController?.abort();
    refreshController = null;
  }

  function abortMutation(): void {
    mutationController?.abort();
    mutationController = null;
  }

  function computeTargetLabels(
    notes: readonly Note[] | null,
    draft: NoteComposerDraft | null = snapshot.noteDraft,
    elementsOverride?: readonly ExcalidrawElement[],
  ): ReadonlyMap<string, TargetLabel> {
    if (!canvas) {
      return new Map();
    }
    const ids = collectRelevantIds(notes, draft);
    if (ids.length === 0) {
      return new Map();
    }
    return canvas.describe(ids, elementsOverride);
  }

  function reconcileFocused(
    notes: readonly Note[] | null,
    selectedIds: readonly string[],
    targetLabels: ReadonlyMap<string, TargetLabel>,
    currentFocused: FocusedNoteState | null,
    currentNotice: FocusNotice | null,
  ): {
    readonly focusedNote: FocusedNoteState | null;
    readonly focusNotice: FocusNotice | null;
  } {
    let nextFocused = currentFocused;
    let nextNotice = currentNotice;

    if (nextFocused !== null) {
      const noteExists = hasNote(notes, nextFocused.noteId);
      const anySurvivor =
        !canvas || nextFocused.targetIds.some((id) => targetLabels.has(id));
      if (
        !noteExists ||
        !anySurvivor ||
        !sameIdSet(selectedIds, nextFocused.targetIds)
      ) {
        nextFocused = null;
        if (nextNotice?.noteId === currentFocused?.noteId) {
          nextNotice = null;
        }
      }
    }

    if (nextNotice !== null && !hasNote(notes, nextNotice.noteId)) {
      nextNotice = null;
    }

    return { focusedNote: nextFocused, focusNotice: nextNotice };
  }

  function updateSnapshot(patch: Partial<ReviewSnapshot>): void {
    const nextNotes =
      patch.notes !== undefined
        ? notesEqual(snapshot.notes, patch.notes)
          ? snapshot.notes
          : patch.notes
        : snapshot.notes;
    const nextSelectedIds =
      patch.selectedIds !== undefined
        ? stringArraysEqual(snapshot.selectedIds, patch.selectedIds)
          ? snapshot.selectedIds
          : patch.selectedIds
        : snapshot.selectedIds;
    const nextTargetLabels =
      patch.targetLabels !== undefined
        ? targetLabelsEqual(snapshot.targetLabels, patch.targetLabels)
          ? snapshot.targetLabels
          : patch.targetLabels
        : snapshot.targetLabels;
    const nextFocusedNote =
      patch.focusedNote !== undefined
        ? focusedNoteEqual(snapshot.focusedNote, patch.focusedNote)
          ? snapshot.focusedNote
          : patch.focusedNote
        : snapshot.focusedNote;
    const nextFocusNotice =
      patch.focusNotice !== undefined
        ? focusNoticeEqual(snapshot.focusNotice, patch.focusNotice)
          ? snapshot.focusNotice
          : patch.focusNotice
        : snapshot.focusNotice;
    const nextNoteDraft =
      patch.noteDraft !== undefined
        ? noteDraftEqual(snapshot.noteDraft, patch.noteDraft)
          ? snapshot.noteDraft
          : patch.noteDraft
        : snapshot.noteDraft;
    const nextVerdictDraft =
      patch.verdictDraft !== undefined
        ? verdictDraftEqual(snapshot.verdictDraft, patch.verdictDraft)
          ? snapshot.verdictDraft
          : patch.verdictDraft
        : snapshot.verdictDraft;
    const nextVerdictSubmit =
      patch.verdictSubmit !== undefined
        ? verdictSubmitEqual(snapshot.verdictSubmit, patch.verdictSubmit)
          ? snapshot.verdictSubmit
          : patch.verdictSubmit
        : snapshot.verdictSubmit;
    const nextMutation =
      patch.mutation !== undefined
        ? mutationEqual(snapshot.mutation, patch.mutation)
          ? snapshot.mutation
          : patch.mutation
        : snapshot.mutation;
    const nextMutationNotice =
      patch.mutationNotice !== undefined
        ? mutationNoticeEqual(snapshot.mutationNotice, patch.mutationNotice)
          ? snapshot.mutationNotice
          : patch.mutationNotice
        : snapshot.mutationNotice;

    const next: ReviewSnapshot = {
      notes: nextNotes,
      freshness: patch.freshness ?? snapshot.freshness,
      connection: patch.connection ?? snapshot.connection,
      error: patch.error !== undefined ? patch.error : snapshot.error,
      refreshing: patch.refreshing ?? snapshot.refreshing,
      selectedIds: nextSelectedIds,
      targetLabels: nextTargetLabels,
      focusedNote: nextFocusedNote,
      focusNotice: nextFocusNotice,
      confirmingDeleteId:
        patch.confirmingDeleteId !== undefined
          ? patch.confirmingDeleteId
          : snapshot.confirmingDeleteId,
      mode: patch.mode ?? snapshot.mode,
      noteDraft: nextNoteDraft,
      verdictDraft: nextVerdictDraft,
      verdictSubmit: nextVerdictSubmit,
      verdictListChangedNotice:
        patch.verdictListChangedNotice !== undefined
          ? patch.verdictListChangedNotice
          : snapshot.verdictListChangedNotice,
      composeFocusTick: patch.composeFocusTick ?? snapshot.composeFocusTick,
      mutation: nextMutation,
      mutationNotice: nextMutationNotice,
    };
    if (
      next.notes === snapshot.notes &&
      next.freshness === snapshot.freshness &&
      next.connection === snapshot.connection &&
      next.error === snapshot.error &&
      next.refreshing === snapshot.refreshing &&
      next.selectedIds === snapshot.selectedIds &&
      next.targetLabels === snapshot.targetLabels &&
      next.focusedNote === snapshot.focusedNote &&
      next.focusNotice === snapshot.focusNotice &&
      next.confirmingDeleteId === snapshot.confirmingDeleteId &&
      next.mode === snapshot.mode &&
      next.noteDraft === snapshot.noteDraft &&
      next.verdictDraft === snapshot.verdictDraft &&
      next.verdictSubmit === snapshot.verdictSubmit &&
      next.verdictListChangedNotice === snapshot.verdictListChangedNotice &&
      next.composeFocusTick === snapshot.composeFocusTick &&
      next.mutation === snapshot.mutation &&
      next.mutationNotice === snapshot.mutationNotice
    ) {
      return;
    }
    snapshot = next;
    for (const listener of [...listeners]) {
      listener();
    }
  }

  function applyNotesSnapshot(
    nextNotes: readonly Note[],
    source: "sse" | "refresh",
  ): void {
    const nextLabels = computeTargetLabels(nextNotes, snapshot.noteDraft);
    const reconciled = reconcileFocused(
      nextNotes,
      snapshot.selectedIds,
      nextLabels,
      snapshot.focusedNote,
      snapshot.focusNotice,
    );
    const nextConfirmingDeleteId =
      snapshot.confirmingDeleteId !== null &&
      hasNote(nextNotes, snapshot.confirmingDeleteId)
        ? snapshot.confirmingDeleteId
        : null;

    let nextMutation = snapshot.mutation;
    let nextMutationNotice = snapshot.mutationNotice;

    if (nextMutation !== null && nextMutation.phase !== "pending") {
      if (nextMutation.kind === "delete") {
        const stillPresent = hasNote(nextNotes, nextMutation.noteId);
        if (!stillPresent) {
          nextMutation = null;
          if (nextMutationNotice?.tone === "warning") {
            nextMutationNotice = null;
          }
        } else if (source === "refresh") {
          nextMutationNotice = {
            tone: "warning",
            message:
              nextMutation.phase === "reconcile"
                ? "Notes refreshed, but the note is still present on the server."
                : "Notes refreshed, but the deleted note is still present on the server.",
          };
          nextMutation = null;
        }
      } else if (nextMutation.kind === "add") {
        if (nextMutation.phase === "updating") {
          const reflected = hasNote(nextNotes, nextMutation.noteId);
          if (reflected) {
            nextMutation = null;
            if (nextMutationNotice?.tone === "warning") {
              nextMutationNotice = null;
            }
          } else if (source === "refresh") {
            nextMutationNotice = {
              tone: "warning",
              message: `Notes refreshed, but the new note (${nextMutation.noteId}) is not on the server (it may have been cleared).`,
            };
            nextMutation = null;
          }
        } else if (nextMutation.phase === "reconcile" && source === "refresh") {
          nextMutationNotice = {
            tone: "info",
            message:
              "Notes refreshed. Check the list below to see whether your note was saved.",
          };
          nextMutation = null;
        }
      }
    }

    updateSnapshot({
      notes: nextNotes,
      freshness: "ready",
      error: null,
      refreshing: false,
      targetLabels: nextLabels,
      confirmingDeleteId: nextConfirmingDeleteId,
      mutation: nextMutation,
      mutationNotice: nextMutationNotice,
      ...reconciled,
    });
  }

  function canStartMutation(): boolean {
    return (
      !disposed &&
      active &&
      snapshot.freshness === "ready" &&
      snapshot.connection === "open" &&
      snapshot.mutation === null
    );
  }

  return {
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    getSnapshot: () => snapshot,
    onOpen() {
      if (disposed || !active) {
        return;
      }
      connectionEpoch += 1;
      abortRefresh();
      updateSnapshot({
        connection: "open",
        freshness: snapshot.notes === null ? "loading" : "stale",
        error: null,
        refreshing: false,
        confirmingDeleteId: null,
      });
    },
    onNotes(data) {
      if (disposed || !active) {
        return;
      }
      notesSeq += 1;
      refreshSeq += 1;
      abortRefresh();
      const frame = decodeNotesFrame(data);
      if (frame.kind === "notes") {
        applyNotesSnapshot(frame.notes, "sse");
        return;
      }
      updateSnapshot({
        freshness: "stale",
        error: frame.kind === "error" ? frame.message : INVALID_FRAME_ERROR,
        refreshing: false,
        confirmingDeleteId: null,
      });
    },
    onError({ closed }) {
      if (disposed || !active) {
        return;
      }
      connectionEpoch += 1;
      refreshSeq += 1;
      abortRefresh();
      updateSnapshot({
        connection: closed ? "closed" : "reconnecting",
        freshness: "stale",
        error: closed ? CLOSED_ERROR : RECONNECTING_ERROR,
        refreshing: false,
        confirmingDeleteId: null,
      });
    },
    async refresh() {
      if (
        disposed ||
        !active ||
        !api?.refresh ||
        snapshot.connection !== "open" ||
        snapshot.mutation?.phase === "pending"
      ) {
        return false;
      }
      abortRefresh();
      const controller = new AbortController();
      refreshController = controller;
      refreshSeq += 1;
      const expectedRefresh = refreshSeq;
      const expectedEpoch = connectionEpoch;
      const expectedNotesSeq = notesSeq;
      const expectedOpEpoch = operationEpoch;

      updateSnapshot({ refreshing: true });
      try {
        const notes = await api.refresh(controller.signal);
        if (
          disposed ||
          !active ||
          controller.signal.aborted ||
          snapshot.connection !== "open" ||
          expectedEpoch !== connectionEpoch ||
          expectedRefresh !== refreshSeq ||
          expectedNotesSeq !== notesSeq ||
          expectedOpEpoch !== operationEpoch
        ) {
          return false;
        }
        refreshController = null;
        applyNotesSnapshot(notes, "refresh");
        return true;
      } catch (error) {
        if (
          disposed ||
          !active ||
          controller.signal.aborted ||
          snapshot.connection !== "open" ||
          expectedEpoch !== connectionEpoch ||
          expectedRefresh !== refreshSeq ||
          expectedNotesSeq !== notesSeq ||
          expectedOpEpoch !== operationEpoch
        ) {
          return false;
        }
        refreshController = null;
        updateSnapshot({
          freshness: "stale",
          error: error instanceof Error ? error.message : String(error),
          refreshing: false,
        });
        return false;
      }
    },
    startCompose(composeOptions) {
      if (disposed || !active) {
        return false;
      }
      const fromShortcut = composeOptions?.fromShortcut ?? false;
      if (snapshot.noteDraft !== null) {
        const nextLabels = computeTargetLabels(
          snapshot.notes,
          snapshot.noteDraft,
        );
        updateSnapshot({
          mode: "compose",
          composeFocusTick: snapshot.composeFocusTick + 1,
          targetLabels: nextLabels,
          confirmingDeleteId: null,
        });
        if (fromShortcut) {
          canvas?.setNotesOpen(true);
        }
        return true;
      }
      const selected = canvas ? canvas.selectedIds() : snapshot.selectedIds;
      if (selected.length === 0) {
        if (fromShortcut) {
          canvas?.showSelectionHint();
        }
        return false;
      }
      const nextDraft: NoteComposerDraft = {
        elementIds: [...selected],
        body: "",
        pendingMissingIds: null,
        validationError: null,
      };
      const nextLabels = computeTargetLabels(snapshot.notes, nextDraft);
      updateSnapshot({
        mode: "compose",
        noteDraft: nextDraft,
        composeFocusTick: snapshot.composeFocusTick + 1,
        targetLabels: nextLabels,
        confirmingDeleteId: null,
        mutationNotice: null,
      });
      if (fromShortcut) {
        canvas?.setNotesOpen(true);
      }
      return true;
    },
    startVerdict() {
      if (disposed || !active) {
        return;
      }
      updateSnapshot({
        mode: "verdict",
        confirmingDeleteId: null,
      });
    },
    backToList() {
      if (disposed || snapshot.mode === "list") {
        return;
      }
      updateSnapshot({ mode: "list" });
    },
    cancelCompose() {
      if (
        disposed ||
        (snapshot.noteDraft === null && snapshot.mode === "list")
      ) {
        return;
      }
      const nextLabels = computeTargetLabels(snapshot.notes, null);
      updateSnapshot({
        mode: "list",
        noteDraft: null,
        targetLabels: nextLabels,
      });
    },
    cancelVerdict() {
      if (disposed || snapshot.verdictSubmit?.phase === "sending") {
        return;
      }
      updateSnapshot({
        mode: "list",
        verdictDraft: EMPTY_VERDICT_DRAFT,
        verdictSubmit: null,
        verdictListChangedNotice: null,
      });
    },
    updateNoteBody(body) {
      if (disposed || !active || snapshot.noteDraft === null) {
        return;
      }
      if (
        snapshot.mutation?.phase === "pending" &&
        snapshot.mutation.kind === "add"
      ) {
        return;
      }
      const validationError =
        body.trim().length > 0 ? null : snapshot.noteDraft.validationError;
      updateSnapshot({
        noteDraft: {
          ...snapshot.noteDraft,
          body,
          validationError,
        },
      });
    },
    updateVerdict(verdict) {
      if (
        disposed ||
        !active ||
        snapshot.verdictSubmit?.phase === "sending" ||
        snapshot.verdictSubmit?.phase === "fallback"
      ) {
        return;
      }
      updateSnapshot({
        verdictDraft: {
          ...snapshot.verdictDraft,
          verdict,
        },
        verdictSubmit:
          snapshot.verdictSubmit?.phase === "error"
            ? null
            : snapshot.verdictSubmit,
      });
    },
    updateGlobalNote(globalNote) {
      if (
        disposed ||
        !active ||
        snapshot.verdictSubmit?.phase === "sending" ||
        snapshot.verdictSubmit?.phase === "fallback"
      ) {
        return;
      }
      updateSnapshot({
        verdictDraft: {
          ...snapshot.verdictDraft,
          globalNote,
        },
        verdictSubmit:
          snapshot.verdictSubmit?.phase === "error"
            ? null
            : snapshot.verdictSubmit,
      });
    },
    prepareCopy(copyOptions) {
      if (disposed || !active) {
        return { ok: false, reason: "Review session is inactive." };
      }
      if (snapshot.verdictSubmit?.phase === "fallback") {
        const { attempt } = snapshot.verdictSubmit;
        const text = formatReviewForClipboard({
          verdict: attempt.verdict,
          globalNote: attempt.globalNote,
          notes: attempt.notes,
          stale: false,
          provenance: "attempt",
        });
        return { ok: true, text, stale: false };
      }
      if (snapshot.verdictDraft.verdict === null) {
        return { ok: false, reason: "Choose a verdict before copying." };
      }
      if (snapshot.notes === null) {
        return {
          ok: false,
          reason: "Notes have not loaded yet; cannot copy review.",
        };
      }
      if (snapshot.mutation !== null) {
        return {
          ok: false,
          reason: "Finish or refresh the current notes update before copying.",
        };
      }
      const stale = snapshot.freshness !== "ready";
      if (stale && !copyOptions?.allowStale) {
        return {
          ok: false,
          reason:
            "Notes may be out of date. Confirm Copy stale review to proceed.",
        };
      }
      const text = formatReviewForClipboard({
        verdict: snapshot.verdictDraft.verdict,
        globalNote: snapshot.verdictDraft.globalNote,
        notes: snapshot.notes,
        stale,
        provenance: "current",
      });
      return { ok: true, text, stale };
    },
    async submitReview() {
      if (
        !canStartMutation() ||
        !api?.submit ||
        snapshot.verdictDraft.verdict === null ||
        snapshot.notes === null ||
        snapshot.verdictSubmit?.phase === "sending" ||
        snapshot.verdictSubmit?.phase === "fallback"
      ) {
        return false;
      }

      const attempt: Attempt = {
        verdict: snapshot.verdictDraft.verdict,
        globalNote: snapshot.verdictDraft.globalNote,
        notes: snapshot.notes.map((note) => ({
          id: note.id,
          elementIds: [...note.elementIds],
          body: note.body,
          createdAt: note.createdAt,
        })),
      };

      abortRefresh();
      abortMutation();
      const controller = new AbortController();
      mutationController = controller;
      operationEpoch += 1;
      const expectedOpEpoch = operationEpoch;

      updateSnapshot({
        mutation: { phase: "pending", kind: "submit" },
        verdictSubmit: { phase: "sending", attempt },
        verdictListChangedNotice: null,
        mutationNotice: null,
      });

      try {
        const result = await api.submit(
          {
            verdict: attempt.verdict,
            globalNote: attempt.globalNote,
          },
          controller.signal,
        );
        if (
          disposed ||
          !active ||
          controller.signal.aborted ||
          expectedOpEpoch !== operationEpoch
        ) {
          return false;
        }
        mutationController = null;
        if (result.delivered) {
          updateSnapshot({
            mode: "list",
            verdictDraft: EMPTY_VERDICT_DRAFT,
            verdictSubmit: null,
            verdictListChangedNotice: null,
            mutation: null,
            mutationNotice: {
              tone: "info",
              message: "Review delivered to waiting agent.",
            },
          });
          return true;
        }
        updateSnapshot({
          mutation: null,
          verdictSubmit: {
            phase: "fallback",
            reason: "no_waiter",
            message:
              "No agent is waiting. Copy this frozen review attempt or try again once an agent is listening.",
            attempt,
          },
        });
        return false;
      } catch (error) {
        if (
          disposed ||
          !active ||
          controller.signal.aborted ||
          expectedOpEpoch !== operationEpoch
        ) {
          return false;
        }
        mutationController = null;
        if (error instanceof ReviewApiError && error.kind === "unavailable") {
          updateSnapshot({
            freshness: "stale",
            error: error.message,
            mutation: null,
            verdictSubmit: { phase: "error", message: error.message },
          });
          return false;
        }
        if (error instanceof ReviewApiError && error.definite) {
          updateSnapshot({
            mutation: null,
            verdictSubmit: { phase: "error", message: error.message },
          });
          return false;
        }
        updateSnapshot({
          mutation: null,
          verdictSubmit: {
            phase: "fallback",
            reason: "uncertain",
            message:
              "Delivery unknown. Copy this frozen review attempt or try again.",
            attempt,
          },
        });
        return false;
      }
    },
    retryVerdict() {
      if (disposed || !active || snapshot.verdictSubmit?.phase !== "fallback") {
        return;
      }
      const diverged =
        snapshot.notes === null ||
        !notesEqual(snapshot.verdictSubmit.attempt.notes, snapshot.notes);
      const count = snapshot.notes?.length ?? 0;
      updateSnapshot({
        mode: "verdict",
        verdictSubmit: null,
        verdictListChangedNotice: diverged
          ? "Live notes changed since your previous attempt (" +
            count +
            (count === 1 ? " note" : " notes") +
            " now). Review before resubmitting."
          : null,
      });
    },
    async submitNoteDraft() {
      const draft = snapshot.noteDraft;
      if (!draft || !canStartMutation() || !api?.add) {
        return false;
      }
      if (draft.body.trim().length === 0) {
        updateSnapshot({
          noteDraft: {
            ...draft,
            validationError: "Enter a note before saving.",
          },
        });
        return false;
      }

      if (canvas) {
        const live = canvas.describe(draft.elementIds);
        const missing = draft.elementIds.filter((id) => !live.has(id));
        const nextLabels = computeTargetLabels(snapshot.notes, draft);
        if (missing.length > 0) {
          const confirmed =
            draft.pendingMissingIds !== null &&
            sameIdSet(missing, draft.pendingMissingIds);
          if (!confirmed) {
            updateSnapshot({
              targetLabels: nextLabels,
              noteDraft: {
                ...draft,
                pendingMissingIds: missing,
                validationError: null,
              },
            });
            return false;
          }
        } else if (draft.pendingMissingIds !== null) {
          updateSnapshot({
            targetLabels: nextLabels,
            noteDraft: {
              ...draft,
              pendingMissingIds: null,
            },
          });
        }
      }

      abortRefresh();
      abortMutation();
      const controller = new AbortController();
      mutationController = controller;
      operationEpoch += 1;
      const expectedOpEpoch = operationEpoch;

      updateSnapshot({
        noteDraft: {
          ...draft,
          validationError: null,
        },
        mutation: { phase: "pending", kind: "add" },
        mutationNotice: null,
      });

      try {
        const created = await api.add(
          { elementIds: [...draft.elementIds], body: draft.body },
          controller.signal,
        );
        if (
          disposed ||
          !active ||
          controller.signal.aborted ||
          expectedOpEpoch !== operationEpoch
        ) {
          return false;
        }
        mutationController = null;
        const alreadyReflected = hasNote(snapshot.notes, created.id);
        const nextLabels = computeTargetLabels(snapshot.notes, null);
        updateSnapshot({
          mode: "list",
          noteDraft: null,
          targetLabels: nextLabels,
          mutation: alreadyReflected
            ? null
            : {
                phase: "updating",
                kind: "add",
                noteId: created.id,
                message: "Updating notes...",
              },
        });
        return true;
      } catch (error) {
        if (
          disposed ||
          !active ||
          controller.signal.aborted ||
          expectedOpEpoch !== operationEpoch
        ) {
          return false;
        }
        mutationController = null;
        if (error instanceof ReviewApiError && error.kind === "unavailable") {
          updateSnapshot({
            freshness: "stale",
            error: error.message,
            mutation: null,
            mutationNotice: { tone: "danger", message: error.message },
          });
          return false;
        }
        if (error instanceof ReviewApiError && error.definite) {
          updateSnapshot({
            mutation: null,
            mutationNotice: { tone: "danger", message: error.message },
          });
          return false;
        }
        updateSnapshot({
          mutation: {
            phase: "reconcile",
            kind: "add",
            message:
              "Could not confirm whether the note was saved. Refresh notes to check current state.",
          },
          mutationNotice: null,
        });
        return false;
      }
    },
    requestDelete(noteId) {
      if (!canStartMutation() || !hasNote(snapshot.notes, noteId)) {
        return;
      }
      updateSnapshot({
        confirmingDeleteId: noteId,
        mutationNotice: null,
      });
    },
    cancelDelete() {
      if (disposed || snapshot.confirmingDeleteId === null) {
        return;
      }
      updateSnapshot({ confirmingDeleteId: null });
    },
    async confirmDelete(noteId) {
      if (
        !canStartMutation() ||
        !api?.remove ||
        !hasNote(snapshot.notes, noteId)
      ) {
        return false;
      }
      abortRefresh();
      abortMutation();
      const controller = new AbortController();
      mutationController = controller;
      operationEpoch += 1;
      const expectedOpEpoch = operationEpoch;
      const expectedConnEpoch = connectionEpoch;

      updateSnapshot({
        confirmingDeleteId: null,
        mutation: { phase: "pending", kind: "delete", noteId },
        mutationNotice: null,
      });

      try {
        await api.remove(noteId, controller.signal);
        if (
          disposed ||
          !active ||
          controller.signal.aborted ||
          expectedOpEpoch !== operationEpoch
        ) {
          return false;
        }
        mutationController = null;
        const stillPresent = hasNote(snapshot.notes, noteId);
        if (!stillPresent) {
          updateSnapshot({ mutation: null });
        } else {
          updateSnapshot({
            mutation: {
              phase: "updating",
              kind: "delete",
              noteId,
              message: "Updating notes...",
            },
          });
        }
        return true;
      } catch (error) {
        if (
          disposed ||
          !active ||
          controller.signal.aborted ||
          expectedOpEpoch !== operationEpoch
        ) {
          return false;
        }
        mutationController = null;
        if (error instanceof ReviewApiError && error.kind === "not_found") {
          const stillPresent = hasNote(snapshot.notes, noteId);
          updateSnapshot({
            mutation: stillPresent
              ? {
                  phase: "updating",
                  kind: "delete",
                  noteId,
                  message: "Note was already removed; updating notes...",
                }
              : null,
            mutationNotice: stillPresent
              ? null
              : { tone: "info", message: "Note was already removed." },
          });
          return false;
        }
        if (error instanceof ReviewApiError && error.kind === "unavailable") {
          updateSnapshot({
            freshness: "stale",
            error: error.message,
            mutation: null,
            mutationNotice: { tone: "danger", message: error.message },
          });
          return false;
        }
        if (error instanceof ReviewApiError && error.definite) {
          updateSnapshot({
            mutation: null,
            mutationNotice: { tone: "danger", message: error.message },
          });
          return false;
        }
        const stillPresent = hasNote(snapshot.notes, noteId);
        if (!stillPresent && expectedConnEpoch === connectionEpoch) {
          updateSnapshot({
            mutation: null,
            mutationNotice: {
              tone: "info",
              message: "Notes updated; note removed.",
            },
          });
          return false;
        }
        updateSnapshot({
          mutation: {
            phase: "reconcile",
            kind: "delete",
            noteId,
            message:
              "Could not confirm deletion. Refresh notes to check current state.",
          },
          mutationNotice: null,
        });
        return false;
      }
    },
    clearMutationNotice() {
      if (disposed || snapshot.mutationNotice === null) {
        return;
      }
      updateSnapshot({ mutationNotice: null });
    },
    syncScene(elements, appState) {
      if (disposed || !active) {
        return;
      }
      const nextSelectedIds = extractSelectedIds(appState.selectedElementIds);
      const selectionChanged = !stringArraysEqual(
        snapshot.selectedIds,
        nextSelectedIds,
      );

      const length = elements.length;
      const version = getSceneVersion(elements);
      const hash = hashElementsVersion(elements);
      const sceneChanged =
        lastSceneStamp === null ||
        lastSceneStamp.length !== length ||
        lastSceneStamp.version !== version ||
        lastSceneStamp.hash !== hash;

      if (!selectionChanged && !sceneChanged) {
        return;
      }

      if (sceneChanged) {
        lastSceneStamp = { length, version, hash };
      }

      const hasTargets =
        (snapshot.notes !== null && snapshot.notes.length > 0) ||
        snapshot.noteDraft !== null;
      const nextLabels =
        sceneChanged && hasTargets
          ? computeTargetLabels(snapshot.notes, snapshot.noteDraft, elements)
          : snapshot.targetLabels;
      const reconciled = reconcileFocused(
        snapshot.notes,
        nextSelectedIds,
        nextLabels,
        snapshot.focusedNote,
        snapshot.focusNotice,
      );
      updateSnapshot({
        selectedIds: nextSelectedIds,
        targetLabels: nextLabels,
        ...reconciled,
      });
    },
    refreshTargets() {
      if (disposed || !active) {
        return;
      }
      lastSceneStamp = null;
      const nextSelectedIds = canvas
        ? canvas.selectedIds()
        : snapshot.selectedIds;
      const nextLabels = computeTargetLabels(
        snapshot.notes,
        snapshot.noteDraft,
      );
      const reconciled = reconcileFocused(
        snapshot.notes,
        nextSelectedIds,
        nextLabels,
        snapshot.focusedNote,
        snapshot.focusNotice,
      );
      updateSnapshot({
        selectedIds: nextSelectedIds,
        targetLabels: nextLabels,
        ...reconciled,
      });
    },
    focusNote(noteId, focusOptions) {
      if (disposed || !active || !canvas) {
        return;
      }
      const note = snapshot.notes?.find((item) => item.id === noteId);
      if (!note) {
        return;
      }
      const result = canvas.focus(note.elementIds);
      const nextLabels = computeTargetLabels(
        snapshot.notes,
        snapshot.noteDraft,
      );
      if (result.focused.length === 0) {
        updateSnapshot({
          targetLabels: nextLabels,
          focusedNote: null,
          focusNotice: {
            kind: "missing",
            noteId: note.id,
            message:
              "All target elements for this note are missing from the canvas.",
          },
        });
        return;
      }
      const focusNotice: FocusNotice | null =
        result.missing.length > 0
          ? {
              kind: "partial",
              noteId: note.id,
              message: `Focused ${result.focused.length} of ${result.focused.length + result.missing.length} targets (${result.missing.length} missing: ${result.missing.join(", ")}).`,
            }
          : null;
      updateSnapshot({
        selectedIds: result.focused,
        targetLabels: nextLabels,
        focusedNote: { noteId: note.id, targetIds: result.focused },
        focusNotice,
      });
      if (focusOptions?.closeOverlay) {
        canvas.setNotesOpen(false);
      }
    },
    activate() {
      if (disposed) {
        return;
      }
      active = true;
    },
    deactivate() {
      if (disposed) {
        return;
      }
      active = false;
      connectionEpoch += 1;
      refreshSeq += 1;
      operationEpoch += 1;
      abortRefresh();
      abortMutation();
      updateSnapshot({
        refreshing: false,
        confirmingDeleteId: null,
        verdictSubmit:
          snapshot.verdictSubmit?.phase === "sending"
            ? null
            : snapshot.verdictSubmit,
        mutation:
          snapshot.mutation?.phase === "pending" ? null : snapshot.mutation,
      });
    },
    dispose() {
      if (disposed) {
        return;
      }
      listeners.clear();
      this.deactivate();
      disposed = true;
    },
  };
}

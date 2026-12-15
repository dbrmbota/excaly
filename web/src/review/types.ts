export type Note = Readonly<{
  id: string;
  elementIds: readonly string[];
  body: string;
  createdAt: string;
}>;

export type Verdict = "approved" | "approved_with_notes" | "changes_requested";

export type NoteDraft = Readonly<{
  elementIds: readonly string[];
  body: string;
}>;

export type ReviewDraft = Readonly<{
  verdict: Verdict | null;
  globalNote: string;
}>;

export type Attempt = Readonly<{
  verdict: Verdict;
  globalNote: string;
  notes: readonly Note[];
}>;

export type FocusResult = {
  focused: readonly string[];
  missing: readonly string[];
};

export interface TargetLabel {
  readonly type: string;
  readonly label?: string;
}

export interface ReviewCanvas {
  selectedIds(): readonly string[];
  describe(ids: readonly string[]): ReadonlyMap<string, TargetLabel>;
  setNotesOpen(force?: boolean): void;
  focus(ids: readonly string[]): FocusResult;
  showSelectionHint(): void;
}

export interface ReviewApi {
  refresh(signal: AbortSignal): Promise<readonly Note[]>;
  add(input: NoteDraft, signal: AbortSignal): Promise<Note>;
  remove(id: string, signal: AbortSignal): Promise<void>;
  submit(
    input: Pick<Attempt, "verdict" | "globalNote">,
    signal: AbortSignal,
  ): Promise<{ delivered: boolean }>;
}

export type ReviewConnectionStatus =
  | "connecting"
  | "open"
  | "reconnecting"
  | "closed";

export type NotesFreshness = "loading" | "ready" | "stale";

export type ReviewMode = "list" | "compose" | "verdict";

export interface NoteComposerDraft {
  readonly elementIds: readonly string[];
  readonly body: string;
  readonly pendingMissingIds: readonly string[] | null;
  readonly validationError: string | null;
}

export interface FocusedNoteState {
  readonly noteId: string;
  readonly targetIds: readonly string[];
}

export interface FocusNotice {
  readonly kind: "partial" | "missing";
  readonly noteId: string;
  readonly message: string;
}

export type MutationState =
  | {
      readonly phase: "pending";
      readonly kind: "delete";
      readonly noteId: string;
    }
  | {
      readonly phase: "pending";
      readonly kind: "add";
    }
  | {
      readonly phase: "pending";
      readonly kind: "submit";
    }
  | {
      readonly phase: "updating";
      readonly kind: "delete" | "add";
      readonly noteId: string;
      readonly message: string;
    }
  | {
      readonly phase: "reconcile";
      readonly kind: "delete";
      readonly noteId: string;
      readonly message: string;
    }
  | {
      readonly phase: "reconcile";
      readonly kind: "add";
      readonly message: string;
    };

export interface MutationNotice {
  readonly tone: "info" | "warning" | "danger";
  readonly message: string;
}

export type VerdictSubmitState =
  | {
      readonly phase: "sending";
      readonly attempt: Attempt;
    }
  | {
      readonly phase: "error";
      readonly message: string;
    }
  | {
      readonly phase: "fallback";
      readonly reason: "no_waiter" | "uncertain";
      readonly message: string;
      readonly attempt: Attempt;
    };

export interface ReviewSnapshot {
  readonly notes: readonly Note[] | null;
  readonly freshness: NotesFreshness;
  readonly connection: ReviewConnectionStatus;
  readonly error: string | null;
  readonly refreshing: boolean;
  readonly selectedIds: readonly string[];
  readonly targetLabels: ReadonlyMap<string, TargetLabel>;
  readonly focusedNote: FocusedNoteState | null;
  readonly focusNotice: FocusNotice | null;
  readonly confirmingDeleteId: string | null;
  readonly mode: ReviewMode;
  readonly noteDraft: NoteComposerDraft | null;
  readonly verdictDraft: ReviewDraft;
  readonly verdictSubmit: VerdictSubmitState | null;
  readonly verdictListChangedNotice: string | null;
  readonly composeFocusTick: number;
  readonly mutation: MutationState | null;
  readonly mutationNotice: MutationNotice | null;
}

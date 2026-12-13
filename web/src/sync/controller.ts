import { CaptureUpdateAction } from "@excalidraw/excalidraw";
import type { RestoredDataState } from "@excalidraw/excalidraw/data/restore";
import type { OrderedExcalidrawElement } from "@excalidraw/excalidraw/element/types";
import type {
  AppState,
  BinaryFiles,
  ExcalidrawImperativeAPI,
} from "@excalidraw/excalidraw/types";
import type {
  FileStatePayload,
  GetFileResult,
  InvalidFileState,
  OkFileState,
  PutFileResult,
  SyncApiClient,
  SyncEventSubscription,
} from "@/sync/api";
import type { SceneBaseline } from "@/sync/baseline";
import {
  extractBaseline,
  isSameBaseline,
  restoreScene,
  serializeScene,
} from "@/sync/baseline";

export const DEFAULT_SAVE_DEBOUNCE_MS = 300;
export const DEFAULT_SAVED_SETTLE_MS = 2000;
export const DEFAULT_CONFLICT_NOTICE_MS = 5000;
export type SyncPhase = "loading" | "ready" | "invalid" | "error";
export type SaveStatus = "idle" | "pending" | "saving" | "saved" | "error";
export type ConnectionStatus =
  | "connecting"
  | "connected"
  | "reconnecting"
  | "disconnected";

export interface ConflictNoticeState {
  readonly id: number;
  readonly revision: number;
}

export interface SyncSnapshot {
  readonly phase: SyncPhase;
  readonly connectionStatus: ConnectionStatus;
  readonly saveStatus: SaveStatus;
  readonly revision: number | null;
  readonly diskError: string | null;
  readonly lastError: string | null;
  readonly conflictNotice: ConflictNoticeState | null;
}

export interface SyncSnapshotStore {
  subscribe(listener: () => void): () => void;
  getSnapshot(): SyncSnapshot;
}

type InvalidSource = "server" | "restore";

type SceneInput = {
  readonly elements: readonly OrderedExcalidrawElement[];
  readonly appState: AppState;
  readonly files: BinaryFiles;
};

export class SyncController implements SyncSnapshotStore {
  private readonly api: SyncApiClient;
  private generation = 0;
  private abortController: AbortController | null = null;
  private debounceTimer: ReturnType<typeof setTimeout> | null = null;
  private savedSettleTimer: ReturnType<typeof setTimeout> | null = null;
  private conflictNoticeTimer: ReturnType<typeof setTimeout> | null = null;
  private nextConflictNoticeId = 0;
  private eventSubscription: SyncEventSubscription | null = null;
  private excalidrawAPI: ExcalidrawImperativeAPI | null = null;
  private baseline: SceneBaseline | null = null;
  private revision: number | null = null;
  private debounceMs = DEFAULT_SAVE_DEBOUNCE_MS;
  private inFlightPut = false;
  private latestScene: SceneInput | null = null;
  private invalidSource: InvalidSource | null = null;
  private bufferedRemote: {
    readonly state: OkFileState;
    readonly conflict: boolean;
  } | null = null;
  private applyingRemote = false;
  private resyncInFlight = false;
  private resyncQueued = false;
  private snapshot: SyncSnapshot = {
    phase: "loading",
    connectionStatus: "connecting",
    saveStatus: "idle",
    revision: null,
    diskError: null,
    lastError: null,
    conflictNotice: null,
  };
  private readonly listeners = new Set<() => void>();

  constructor(api: SyncApiClient) {
    this.api = api;
  }

  subscribe(listener: () => void): () => void {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  }

  getSnapshot(): SyncSnapshot {
    return this.snapshot;
  }

  async loadInitialData(): Promise<RestoredDataState | null> {
    this.generation += 1;
    const generation = this.generation;
    this.abortController?.abort();
    const abortController = new AbortController();
    this.abortController = abortController;
    this.clearSaveTimer();
    this.clearSavedSettleTimer();
    this.clearConflictNoticeTimer();
    this.inFlightPut = false;
    this.latestScene = null;
    this.invalidSource = null;
    this.baseline = null;
    this.revision = null;
    this.clearBufferedRemote();
    this.resyncInFlight = false;
    this.resyncQueued = false;
    this.setSnapshot({
      phase: "loading",
      connectionStatus: "connecting",
      saveStatus: "idle",
      revision: null,
      diskError: null,
      lastError: null,
      conflictNotice: null,
    });
    this.openEvents(generation);

    let result: GetFileResult;
    try {
      result = await this.api.getFile(abortController.signal);
    } catch (error) {
      result = {
        kind: "error",
        message: error instanceof Error ? error.message : String(error),
      };
    }
    if (generation !== this.generation) {
      return null;
    }

    const invalidRevision =
      this.snapshot.phase === "invalid" ? this.revision : null;
    const buffered = this.bufferedRemote?.state ?? null;
    this.bufferedRemote = null;
    const resultRevision = "revision" in result ? result.revision : -1;
    const resultDebounce =
      "testDebounceMs" in result ? result.testDebounceMs : undefined;

    if (buffered !== null && buffered.revision > resultRevision) {
      const restored = restoreScene(buffered.content);
      const invalidWins =
        invalidRevision !== null && invalidRevision >= buffered.revision;
      this.revision = invalidWins ? invalidRevision : buffered.revision;
      if (!restored.ok) {
        this.debounceMs =
          buffered.testDebounceMs ?? resultDebounce ?? DEFAULT_SAVE_DEBOUNCE_MS;
        if (!invalidWins) {
          this.invalidSource = "restore";
        }
        this.setSnapshot({
          phase: "invalid",
          revision: this.revision,
          diskError: invalidWins ? this.snapshot.diskError : restored.error,
        });
        return null;
      }
      this.baseline = extractBaseline(
        restored.scene.elements,
        restored.scene.appState as AppState,
        restored.scene.files,
      );
      this.debounceMs =
        buffered.testDebounceMs ?? resultDebounce ?? DEFAULT_SAVE_DEBOUNCE_MS;
      if (!invalidWins) {
        this.invalidSource = null;
      }
      this.setSnapshot({
        phase: invalidWins ? "invalid" : "ready",
        saveStatus: "idle",
        revision: this.revision,
        diskError: invalidWins ? this.snapshot.diskError : null,
        lastError: null,
      });
      return restored.scene;
    }

    if (invalidRevision !== null && resultRevision <= invalidRevision) {
      this.debounceMs = resultDebounce ?? DEFAULT_SAVE_DEBOUNCE_MS;
      return null;
    }

    if (result.kind === "error") {
      this.setSnapshot({ phase: "error", lastError: result.message });
      return null;
    }
    if (result.kind === "invalid") {
      this.revision = result.revision;
      this.invalidSource = "server";
      this.debounceMs = result.testDebounceMs ?? DEFAULT_SAVE_DEBOUNCE_MS;
      this.setSnapshot({
        phase: "invalid",
        revision: result.revision,
        diskError: result.error,
      });
      return null;
    }

    this.revision = result.revision;
    const restored = restoreScene(result.content);
    if (!restored.ok) {
      this.invalidSource = "restore";
      this.debounceMs = result.testDebounceMs ?? DEFAULT_SAVE_DEBOUNCE_MS;
      this.setSnapshot({
        phase: "invalid",
        revision: result.revision,
        diskError: restored.error,
      });
      return null;
    }
    this.baseline = extractBaseline(
      restored.scene.elements,
      restored.scene.appState as AppState,
      restored.scene.files,
    );
    this.debounceMs = result.testDebounceMs ?? DEFAULT_SAVE_DEBOUNCE_MS;
    this.invalidSource = null;
    this.setSnapshot({
      phase: "ready",
      saveStatus: "idle",
      revision: result.revision,
      diskError: null,
      lastError: null,
    });
    return restored.scene;
  }

  handleChange(
    elements: readonly OrderedExcalidrawElement[],
    appState: AppState,
    files: BinaryFiles,
  ): void {
    if (this.applyingRemote) {
      return;
    }
    if (this.snapshot.phase !== "ready" || this.baseline === null) {
      return;
    }
    this.latestScene = { elements, appState, files };
    if (this.inFlightPut) {
      return;
    }
    if (this.hasPendingEdit()) {
      this.clearSavedSettleTimer();
      this.setSnapshot({ saveStatus: "pending" });
      this.scheduleSave();
    } else {
      this.clearSaveTimer();
      if (this.flushBufferedRemote()) {
        return;
      }
      if (this.snapshot.saveStatus !== "saved") {
        this.setSnapshot({ saveStatus: "idle" });
      }
    }
  }

  attachAPI(api: ExcalidrawImperativeAPI): void {
    this.excalidrawAPI = api;
    this.flushBufferedRemote();
  }

  forceOverwrite(): void {
    const api = this.excalidrawAPI;
    const baseRevision = this.revision;
    if (
      this.snapshot.phase !== "invalid" ||
      this.inFlightPut ||
      baseRevision === null ||
      api === null
    ) {
      return;
    }
    const generation = this.generation;
    const scene: SceneInput = {
      elements: api.getSceneElements(),
      appState: api.getAppState(),
      files: api.getFiles(),
    };
    const sentBaseline = extractBaseline(
      scene.elements,
      scene.appState,
      scene.files,
    );
    const serializedContent = serializeScene(
      scene.elements,
      scene.appState,
      scene.files,
    );
    this.inFlightPut = true;
    this.setSnapshot({ saveStatus: "saving", lastError: null });
    this.api
      .putFile(
        {
          baseRevision,
          force: this.invalidSource !== "restore",
          serializedContent,
        },
        this.abortController?.signal,
      )
      .then(
        (result) =>
          this.applyForcePutResult(
            generation,
            sentBaseline,
            serializedContent,
            result,
          ),
        (error: unknown) =>
          this.applyForcePutResult(
            generation,
            sentBaseline,
            serializedContent,
            {
              kind: "error",
              message: error instanceof Error ? error.message : String(error),
            },
          ),
      );
  }

  private applyForcePutResult(
    generation: number,
    sentBaseline: SceneBaseline,
    sentSerializedContent: string,
    result: PutFileResult,
  ): void {
    if (generation !== this.generation) {
      return;
    }
    this.inFlightPut = false;

    if (result.kind === "conflict") {
      this.resolveConflict(result.state);
      return;
    }
    if (result.kind === "error") {
      this.setSnapshot({ saveStatus: "error", lastError: result.message });
      this.flushBufferedRemote();
      return;
    }

    if (this.revision !== null && result.revision <= this.revision) {
      if (this.snapshot.phase === "invalid") {
        this.setSnapshot({ saveStatus: "idle" });
      }
      this.flushBufferedRemote();
      return;
    }

    this.revision = result.revision;
    this.baseline = sentBaseline;
    this.invalidSource = null;

    const api = this.excalidrawAPI;
    const liveScene: SceneInput | null =
      api === null
        ? null
        : {
            elements: api.getSceneElements(),
            appState: api.getAppState(),
            files: api.getFiles(),
          };
    // Serialized compare also catches edits the baseline hash misses
    // (it hashes versionNonce only, not element properties).
    const editedDuringFlight =
      liveScene !== null &&
      (!isSameBaseline(
        extractBaseline(
          liveScene.elements,
          liveScene.appState,
          liveScene.files,
        ),
        sentBaseline,
      ) ||
        serializeScene(
          liveScene.elements,
          liveScene.appState,
          liveScene.files,
        ) !== sentSerializedContent);
    if (editedDuringFlight && liveScene !== null) {
      this.latestScene = liveScene;
      this.setSnapshot({
        phase: "ready",
        revision: result.revision,
        diskError: null,
        lastError: null,
        saveStatus: "pending",
      });
      this.scheduleSave(true);
      return;
    }

    this.setSnapshot({
      phase: "ready",
      revision: result.revision,
      diskError: null,
      lastError: null,
      saveStatus: "saved",
    });
    this.startSavedSettleTimer();
    this.flushBufferedRemote();
  }

  dismissConflictNotice(): void {
    this.clearConflictNoticeTimer();
    this.setSnapshot({ conflictNotice: null });
  }

  deactivate(): void {
    this.generation += 1;
    this.eventSubscription?.close();
    this.eventSubscription = null;
    this.clearSaveTimer();
    this.clearSavedSettleTimer();
    this.clearConflictNoticeTimer();
    this.abortController?.abort();
    this.abortController = null;
    this.inFlightPut = false;
    this.latestScene = null;
    this.invalidSource = null;
    // Clearing the baseline stops late onChange echoes from scheduling saves.
    this.baseline = null;
    this.excalidrawAPI = null;
    this.bufferedRemote = null;
    this.resyncInFlight = false;
    this.resyncQueued = false;
    this.setSnapshot({ saveStatus: "idle", conflictNotice: null });
  }

  private openEvents(generation: number): void {
    this.eventSubscription?.close();
    this.eventSubscription = this.api.subscribeEvents({
      onOpen: () => {
        if (generation === this.generation) {
          this.handleEventOpen(generation);
        }
      },
      onScene: (state) => {
        if (generation === this.generation) {
          this.handleRemoteState(state);
        }
      },
      onInvalid: (state) => {
        if (generation === this.generation) {
          this.handleInvalidState(state);
        }
      },
      onError: ({ closed }) => {
        if (generation === this.generation) {
          this.handleEventError(closed);
        }
      },
    });
  }

  private handleEventOpen(generation: number): void {
    if (generation !== this.generation) {
      return;
    }
    this.setSnapshot({ connectionStatus: "connected" });
    if (this.snapshot.phase !== "loading") {
      this.resyncFromDisk(generation);
    }
  }

  private handleEventError(closed: boolean): void {
    if (closed) {
      this.eventSubscription?.close();
      this.eventSubscription = null;
    }
    this.setSnapshot({
      connectionStatus: closed ? "disconnected" : "reconnecting",
    });
  }

  private handleRemoteState(state: OkFileState): void {
    if (this.snapshot.phase === "loading") {
      this.bufferRemoteState(state);
      return;
    }
    if (this.snapshot.phase !== "ready" && this.snapshot.phase !== "invalid") {
      return;
    }
    const recoveringFromInvalid = this.snapshot.phase === "invalid";
    if (this.revision !== null && state.revision <= this.revision) {
      return;
    }
    if (
      this.inFlightPut ||
      this.excalidrawAPI === null ||
      this.hasPendingEdit()
    ) {
      this.bufferRemoteState(state, recoveringFromInvalid);
      return;
    }
    if (this.applyRemoteScene(state) && recoveringFromInvalid) {
      this.showConflictNotice(state.revision);
    }
  }

  private handleInvalidState(
    state: InvalidFileState,
    source: InvalidSource = "server",
  ): void {
    if (
      this.snapshot.phase !== "ready" &&
      this.snapshot.phase !== "loading" &&
      this.snapshot.phase !== "invalid"
    ) {
      return;
    }
    if (
      this.snapshot.phase !== "loading" &&
      this.revision !== null &&
      state.revision <= this.revision
    ) {
      return;
    }
    this.invalidSource = source;
    this.latestScene = null;
    this.revision = state.revision;
    this.clearSaveTimer();
    this.clearSavedSettleTimer();
    this.clearConflictNoticeTimer();
    if (this.snapshot.phase !== "loading") {
      this.bufferedRemote = null;
    }
    this.setSnapshot({
      phase: "invalid",
      revision: state.revision,
      diskError: state.error,
      saveStatus: "idle",
      lastError: null,
      conflictNotice: null,
    });
  }

  private clearBufferedRemote(): void {
    this.bufferedRemote = null;
  }

  private bufferRemoteState(state: OkFileState, conflict = false): void {
    if (this.bufferedRemote === null) {
      this.bufferedRemote = { state, conflict };
      return;
    }
    if (state.revision > this.bufferedRemote.state.revision) {
      this.bufferedRemote = {
        state,
        conflict: this.bufferedRemote.conflict || conflict,
      };
    } else if (
      state.revision === this.bufferedRemote.state.revision &&
      conflict &&
      !this.bufferedRemote.conflict
    ) {
      this.bufferedRemote = {
        state: this.bufferedRemote.state,
        conflict: true,
      };
    }
  }

  private applyRemoteScene(state: OkFileState): boolean {
    const api = this.excalidrawAPI;
    if (api === null) {
      return false;
    }
    const restored = restoreScene(state.content);
    if (!restored.ok) {
      this.handleInvalidState(
        {
          status: "invalid",
          revision: state.revision,
          error: restored.error,
        },
        "restore",
      );
      return false;
    }
    this.clearSaveTimer();
    this.clearSavedSettleTimer();
    this.revision = state.revision;
    this.latestScene = null;
    this.invalidSource = null;
    const files = restored.scene.files;
    this.applyingRemote = true;
    try {
      if (Object.keys(files).length > 0) {
        api.addFiles(Object.values(files));
      }
      const effectiveFiles = api.getFiles() ?? files;
      this.baseline = extractBaseline(
        restored.scene.elements,
        restored.scene.appState as AppState,
        effectiveFiles,
      );
      const appState = restored.scene.appState as AppState;
      api.updateScene({
        elements: restored.scene.elements,
        appState: {
          viewBackgroundColor: appState.viewBackgroundColor,
          gridSize: appState.gridSize,
          gridStep: appState.gridStep,
          gridModeEnabled: appState.gridModeEnabled,
        },
        captureUpdate: CaptureUpdateAction.NEVER,
      });
    } finally {
      this.applyingRemote = false;
    }
    this.setSnapshot({
      phase: "ready",
      revision: state.revision,
      diskError: null,
      lastError: null,
      saveStatus: "idle",
    });
    return true;
  }

  private resolveConflict(state: FileStatePayload): void {
    if (this.revision !== null && state.revision <= this.revision) {
      if (this.snapshot.saveStatus === "saving") {
        this.setSnapshot({ saveStatus: "idle" });
      }
      return;
    }
    if (state.status === "invalid") {
      this.handleInvalidState(state, "server");
      return;
    }
    if (this.snapshot.phase !== "ready" && this.snapshot.phase !== "invalid") {
      return;
    }
    this.clearSaveTimer();
    this.clearSavedSettleTimer();
    const buffered = this.bufferedRemote;
    this.bufferedRemote = null;
    const target =
      buffered !== null && buffered.state.revision > state.revision
        ? buffered.state
        : state;
    if (this.excalidrawAPI === null) {
      this.latestScene = null;
      this.bufferRemoteState(target, true);
      this.setSnapshot({ saveStatus: "idle", lastError: null });
      return;
    }
    if (this.applyRemoteScene(target)) {
      this.showConflictNotice(target.revision);
    }
  }

  private showConflictNotice(revision: number): void {
    this.clearConflictNoticeTimer();
    this.nextConflictNoticeId += 1;
    const noticeId = this.nextConflictNoticeId;
    const generation = this.generation;
    this.setSnapshot({
      conflictNotice: { id: noticeId, revision },
    });
    this.conflictNoticeTimer = setTimeout(() => {
      this.conflictNoticeTimer = null;
      if (
        generation !== this.generation ||
        this.snapshot.conflictNotice?.id !== noticeId
      ) {
        return;
      }
      this.setSnapshot({ conflictNotice: null });
    }, DEFAULT_CONFLICT_NOTICE_MS);
  }

  private clearConflictNoticeTimer(): void {
    if (this.conflictNoticeTimer !== null) {
      clearTimeout(this.conflictNoticeTimer);
      this.conflictNoticeTimer = null;
    }
  }

  private flushBufferedRemote(): boolean {
    if (this.excalidrawAPI === null || this.bufferedRemote === null) {
      return false;
    }
    if (this.hasPendingEdit()) {
      return false;
    }
    const { state, conflict } = this.bufferedRemote;
    this.bufferedRemote = null;
    if (this.revision !== null && state.revision <= this.revision) {
      return false;
    }
    if (!this.applyRemoteScene(state)) {
      return false;
    }
    if (conflict) {
      this.showConflictNotice(state.revision);
    }
    return true;
  }

  private resyncFromDisk(generation: number): void {
    if (this.resyncInFlight) {
      this.resyncQueued = true;
      return;
    }
    this.resyncInFlight = true;
    this.api.getFile(this.abortController?.signal).then(
      (result) => this.applyResyncResult(generation, result),
      (error: unknown) =>
        this.applyResyncResult(generation, {
          kind: "error",
          message: error instanceof Error ? error.message : String(error),
        }),
    );
  }

  private applyResyncResult(generation: number, result: GetFileResult): void {
    this.resyncInFlight = false;
    if (generation !== this.generation) {
      return;
    }
    if (result.kind === "ok") {
      if (
        this.snapshot.phase === "ready" &&
        this.snapshot.saveStatus === "error" &&
        this.hasPendingEdit()
      ) {
        if (this.revision !== null && result.revision === this.revision) {
          this.setSnapshot({ saveStatus: "pending" });
          this.scheduleSave();
        } else if (this.revision === null || result.revision > this.revision) {
          this.resolveConflict({
            status: "ok",
            revision: result.revision,
            content: result.content,
          });
        }
      } else {
        this.handleRemoteState({
          status: "ok",
          revision: result.revision,
          content: result.content,
        });
      }
    } else if (result.kind === "invalid") {
      this.handleInvalidState(
        {
          status: "invalid",
          revision: result.revision,
          error: result.error,
        },
        "server",
      );
    }
    if (this.resyncQueued) {
      this.resyncQueued = false;
      this.resyncFromDisk(generation);
    }
  }

  private startSavedSettleTimer(): void {
    this.clearSavedSettleTimer();
    const generation = this.generation;
    this.savedSettleTimer = setTimeout(() => {
      this.savedSettleTimer = null;
      if (generation !== this.generation) {
        return;
      }
      if (this.snapshot.saveStatus === "saved") {
        this.setSnapshot({ saveStatus: "idle" });
      }
    }, DEFAULT_SAVED_SETTLE_MS);
  }

  private clearSavedSettleTimer(): void {
    if (this.savedSettleTimer !== null) {
      clearTimeout(this.savedSettleTimer);
      this.savedSettleTimer = null;
    }
  }

  private setSnapshot(patch: Partial<SyncSnapshot>): void {
    const keys = Object.keys(patch) as (keyof SyncSnapshot)[];
    if (keys.every((key) => this.snapshot[key] === patch[key])) {
      return;
    }
    this.snapshot = { ...this.snapshot, ...patch };
    for (const listener of this.listeners) {
      listener();
    }
  }

  private scheduleSave(force = false): void {
    this.clearSaveTimer();
    const generation = this.generation;
    this.debounceTimer = setTimeout(
      () => this.flush(generation, force),
      this.debounceMs,
    );
  }

  private clearSaveTimer(): void {
    if (this.debounceTimer !== null) {
      clearTimeout(this.debounceTimer);
      this.debounceTimer = null;
    }
  }

  private hasPendingEdit(): boolean {
    if (this.snapshot.phase !== "ready") {
      return false;
    }
    if (this.latestScene === null || this.baseline === null) {
      return false;
    }
    const { elements, appState, files } = this.latestScene;
    return !isSameBaseline(
      extractBaseline(elements, appState, files),
      this.baseline,
    );
  }

  private flush(generation: number, force = false): void {
    this.debounceTimer = null;
    const scene = this.latestScene;
    const baseline = this.baseline;
    const baseRevision = this.revision;
    if (
      generation !== this.generation ||
      this.inFlightPut ||
      scene === null ||
      baseline === null ||
      baseRevision === null
    ) {
      return;
    }

    const sentBaseline = extractBaseline(
      scene.elements,
      scene.appState,
      scene.files,
    );
    if (!force && isSameBaseline(sentBaseline, baseline)) {
      this.setSnapshot({ saveStatus: "idle" });
      return;
    }

    this.inFlightPut = true;
    this.setSnapshot({ saveStatus: "saving" });
    const serializedContent = serializeScene(
      scene.elements,
      scene.appState,
      scene.files,
    );
    this.api
      .putFile(
        { baseRevision, force: false, serializedContent },
        this.abortController?.signal,
      )
      .then(
        (result) =>
          this.applyPutResult(generation, scene, sentBaseline, result),
        (error: unknown) =>
          this.applyPutResult(generation, scene, sentBaseline, {
            kind: "error",
            message: error instanceof Error ? error.message : String(error),
          }),
      );
  }

  private applyPutResult(
    generation: number,
    sentScene: SceneInput,
    sentBaseline: SceneBaseline,
    result: PutFileResult,
  ): void {
    if (generation !== this.generation) {
      return;
    }
    this.inFlightPut = false;

    if (result.kind === "conflict") {
      this.resolveConflict(result.state);
      return;
    }

    // A newer edit is any scene object other than the one that was sent.
    const newerEdit = this.latestScene !== sentScene;
    if (result.kind === "error") {
      this.setSnapshot({ saveStatus: "error", lastError: result.message });
      if (newerEdit && this.hasPendingEdit()) {
        this.setSnapshot({ saveStatus: "pending" });
        this.scheduleSave();
      }
      return;
    }

    this.revision = result.revision;
    this.baseline = sentBaseline;
    if (newerEdit && this.hasPendingEdit()) {
      this.setSnapshot({
        revision: result.revision,
        lastError: null,
        saveStatus: "pending",
      });
      this.scheduleSave();
    } else {
      this.setSnapshot({
        revision: result.revision,
        lastError: null,
        saveStatus: "saved",
      });
      this.startSavedSettleTimer();
    }
    this.flushBufferedRemote();
  }
}

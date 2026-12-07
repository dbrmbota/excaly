import type { RestoredDataState } from "@excalidraw/excalidraw/data/restore";
import type { OrderedExcalidrawElement } from "@excalidraw/excalidraw/element/types";
import type {
  AppState,
  BinaryFiles,
  ExcalidrawImperativeAPI,
} from "@excalidraw/excalidraw/types";
import type { GetFileResult, PutFileResult, SyncApiClient } from "@/sync/api";
import type { SceneBaseline } from "@/sync/baseline";
import {
  extractBaseline,
  isSameBaseline,
  restoreScene,
  serializeScene,
} from "@/sync/baseline";

export const DEFAULT_SAVE_DEBOUNCE_MS = 300;
export type SyncPhase = "loading" | "ready" | "invalid" | "conflict" | "error";
export type SaveStatus = "idle" | "pending" | "saving" | "saved" | "error";

export interface SyncSnapshot {
  readonly phase: SyncPhase;
  readonly saveStatus: SaveStatus;
  readonly revision: number | null;
  readonly diskError: string | null;
  readonly lastError: string | null;
}

type SceneInput = {
  readonly elements: readonly OrderedExcalidrawElement[];
  readonly appState: AppState;
  readonly files: BinaryFiles;
};

export class SyncController {
  private readonly api: SyncApiClient;
  private generation = 0;
  private abortController: AbortController | null = null;
  private debounceTimer: ReturnType<typeof setTimeout> | null = null;
  private baseline: SceneBaseline | null = null;
  private revision: number | null = null;
  private debounceMs = DEFAULT_SAVE_DEBOUNCE_MS;
  private inFlightPut = false;
  private latestScene: SceneInput | null = null;
  private snapshot: SyncSnapshot = {
    phase: "loading",
    saveStatus: "idle",
    revision: null,
    diskError: null,
    lastError: null,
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
    this.inFlightPut = false;
    this.latestScene = null;
    this.baseline = null;
    this.revision = null;
    this.setSnapshot({
      phase: "loading",
      saveStatus: "idle",
      revision: null,
      diskError: null,
      lastError: null,
    });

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

    if (result.kind === "error") {
      this.setSnapshot({ phase: "error", lastError: result.message });
      return null;
    }
    if (result.kind === "invalid") {
      this.revision = result.revision;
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
    if (this.snapshot.phase !== "ready" || this.baseline === null) {
      return;
    }
    this.latestScene = { elements, appState, files };
    if (this.inFlightPut) {
      return;
    }
    if (this.hasPendingEdit()) {
      this.setSnapshot({ saveStatus: "pending" });
      this.scheduleSave();
    } else {
      this.clearSaveTimer();
      this.setSnapshot({ saveStatus: "idle" });
    }
  }

  attachAPI(_api: ExcalidrawImperativeAPI): void {}

  deactivate(): void {
    this.generation += 1;
    this.clearSaveTimer();
    this.abortController?.abort();
    this.abortController = null;
    this.inFlightPut = false;
    this.latestScene = null;
    // Clearing the baseline stops late onChange echoes from scheduling saves.
    this.baseline = null;
    this.setSnapshot({ saveStatus: "idle" });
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

  private scheduleSave(): void {
    this.clearSaveTimer();
    const generation = this.generation;
    this.debounceTimer = setTimeout(
      () => this.flush(generation),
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
    if (this.latestScene === null || this.baseline === null) {
      return false;
    }
    const { elements, appState, files } = this.latestScene;
    return !isSameBaseline(
      extractBaseline(elements, appState, files),
      this.baseline,
    );
  }

  private flush(generation: number): void {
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
    if (isSameBaseline(sentBaseline, baseline)) {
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
      this.revision = result.state.revision;
      this.clearSaveTimer();
      this.setSnapshot({
        phase: result.state.status === "ok" ? "conflict" : "invalid",
        revision: result.state.revision,
        diskError:
          result.state.status === "invalid" ? result.state.error : null,
        saveStatus: "idle",
      });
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
    }
  }
}

import type { RestoredDataState } from "@excalidraw/excalidraw/data/restore";
import type { OrderedExcalidrawElement } from "@excalidraw/excalidraw/element/types";
import type {
  AppState,
  BinaryFiles,
  ExcalidrawImperativeAPI,
} from "@excalidraw/excalidraw/types";
import { useCallback, useEffect, useMemo, useRef } from "react";
import type { SyncApiClient } from "@/sync/api";
import { createSyncApiClient } from "@/sync/api";
import type { SyncSnapshotStore } from "@/sync/controller";
import { SyncController } from "@/sync/controller";

export interface FileSync {
  readonly store: SyncSnapshotStore;
  readonly loadInitialData: () => Promise<RestoredDataState | null>;
  readonly handleChange: (
    elements: readonly OrderedExcalidrawElement[],
    appState: AppState,
    files: BinaryFiles,
  ) => void;
  readonly attachAPI: (api: ExcalidrawImperativeAPI) => void;
  readonly dismissConflictNotice: () => void;
  readonly forceOverwrite: () => void;
}

export function useFileSync(api?: SyncApiClient): FileSync {
  const controllerRef = useRef<SyncController | null>(null);
  if (controllerRef.current === null) {
    controllerRef.current = new SyncController(api ?? createSyncApiClient());
  }
  const controller = controllerRef.current;

  useEffect(() => () => controller.deactivate(), [controller]);

  const store = useMemo<SyncSnapshotStore>(
    () => ({
      subscribe: (listener) => controller.subscribe(listener),
      getSnapshot: () => controller.getSnapshot(),
    }),
    [controller],
  );

  const loadInitialData = useCallback(
    () => controller.loadInitialData(),
    [controller],
  );
  const handleChange = useCallback(
    (
      elements: readonly OrderedExcalidrawElement[],
      appState: AppState,
      files: BinaryFiles,
    ) => controller.handleChange(elements, appState, files),
    [controller],
  );
  const attachAPI = useCallback(
    (excalidrawAPI: ExcalidrawImperativeAPI) =>
      controller.attachAPI(excalidrawAPI),
    [controller],
  );
  const dismissConflictNotice = useCallback(
    () => controller.dismissConflictNotice(),
    [controller],
  );
  const forceOverwrite = useCallback(
    () => controller.forceOverwrite(),
    [controller],
  );

  return {
    store,
    loadInitialData,
    handleChange,
    attachAPI,
    dismissConflictNotice,
    forceOverwrite,
  };
}

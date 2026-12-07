import type { RestoredDataState } from "@excalidraw/excalidraw/data/restore";
import type { OrderedExcalidrawElement } from "@excalidraw/excalidraw/element/types";
import type {
  AppState,
  BinaryFiles,
  ExcalidrawImperativeAPI,
} from "@excalidraw/excalidraw/types";
import { useCallback, useEffect, useRef, useSyncExternalStore } from "react";
import type { SyncApiClient } from "@/sync/api";
import { createSyncApiClient } from "@/sync/api";
import type { SyncSnapshot } from "@/sync/controller";
import { SyncController } from "@/sync/controller";

export interface FileSync {
  readonly snapshot: SyncSnapshot;
  readonly loadInitialData: () => Promise<RestoredDataState | null>;
  readonly handleChange: (
    elements: readonly OrderedExcalidrawElement[],
    appState: AppState,
    files: BinaryFiles,
  ) => void;
  readonly attachAPI: (api: ExcalidrawImperativeAPI) => void;
}

export function useFileSync(api?: SyncApiClient): FileSync {
  const controllerRef = useRef<SyncController | null>(null);
  if (controllerRef.current === null) {
    controllerRef.current = new SyncController(api ?? createSyncApiClient());
  }
  const controller = controllerRef.current;

  const subscribe = useCallback(
    (listener: () => void) => controller.subscribe(listener),
    [controller],
  );
  const getSnapshot = useCallback(() => controller.getSnapshot(), [controller]);
  const snapshot = useSyncExternalStore(subscribe, getSnapshot);

  useEffect(() => () => controller.deactivate(), [controller]);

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

  return { snapshot, loadInitialData, handleChange, attachAPI };
}

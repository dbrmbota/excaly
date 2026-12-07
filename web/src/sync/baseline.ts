import {
  getNonDeletedElements,
  hashElementsVersion,
  hashString,
  restore,
  serializeAsJSON,
} from "@excalidraw/excalidraw";
import type { RestoredDataState } from "@excalidraw/excalidraw/data/restore";
import type { ImportedDataState } from "@excalidraw/excalidraw/data/types";
import type {
  ExcalidrawElement,
  FileId,
} from "@excalidraw/excalidraw/element/types";
import type {
  AppState,
  BinaryFileData,
  BinaryFiles,
} from "@excalidraw/excalidraw/types";

export interface PersistedAppState {
  readonly viewBackgroundColor: string | undefined;
  readonly gridSize: number | undefined;
  readonly gridStep: number | undefined;
  readonly gridModeEnabled: boolean | undefined;
}

export interface SceneBaseline {
  readonly elementsHash: number;
  readonly appState: PersistedAppState;
  readonly filesHash: number;
  readonly activeFileCount: number;
}

export type RestoreSceneResult =
  | { readonly ok: true; readonly scene: RestoredDataState }
  | { readonly ok: false; readonly error: string };

export function restoreScene(raw: unknown): RestoreSceneResult {
  try {
    const scene = restore(raw as ImportedDataState, null, null, {
      repairBindings: true,
    });
    return { ok: true, scene };
  } catch (error) {
    return {
      ok: false,
      error: error instanceof Error ? error.message : String(error),
    };
  }
}

export function extractBaseline(
  elements: readonly ExcalidrawElement[],
  appState: AppState,
  files: BinaryFiles,
): SceneBaseline {
  const activeFileList = activeFiles(elements, files);
  return {
    elementsHash: hashElementsVersion(getNonDeletedElements(elements)),
    appState: {
      viewBackgroundColor: appState.viewBackgroundColor,
      gridSize: appState.gridSize,
      gridStep: appState.gridStep,
      gridModeEnabled: appState.gridModeEnabled,
    },
    filesHash:
      activeFileList.length === 0
        ? 0
        : hashString(
            activeFileList
              .map(
                (file) =>
                  `${file.id}\0${file.mimeType}\0${file.version ?? 0}\0${file.dataURL}`,
              )
              .join("\n"),
          ),
    activeFileCount: activeFileList.length,
  };
}

export function isSameBaseline(a: SceneBaseline, b: SceneBaseline): boolean {
  return (
    a.elementsHash === b.elementsHash &&
    a.filesHash === b.filesHash &&
    a.activeFileCount === b.activeFileCount &&
    a.appState.viewBackgroundColor === b.appState.viewBackgroundColor &&
    a.appState.gridSize === b.appState.gridSize &&
    a.appState.gridStep === b.appState.gridStep &&
    a.appState.gridModeEnabled === b.appState.gridModeEnabled
  );
}

export function serializeScene(
  elements: readonly ExcalidrawElement[],
  appState: AppState,
  files: BinaryFiles,
): string {
  return serializeAsJSON(elements, appState, files, "local");
}

function activeFiles(
  elements: readonly ExcalidrawElement[],
  files: BinaryFiles,
): BinaryFileData[] {
  const ids = new Set<FileId>();
  for (const element of getNonDeletedElements(elements)) {
    if (
      "fileId" in element &&
      element.fileId !== null &&
      files[element.fileId] !== undefined
    ) {
      ids.add(element.fileId);
    }
  }
  return [...ids].sort().map((id) => files[id]);
}

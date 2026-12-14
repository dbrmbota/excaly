import { Excalidraw } from "@excalidraw/excalidraw";
import type { OrderedExcalidrawElement } from "@excalidraw/excalidraw/element/types";
import type { AppState, BinaryFiles } from "@excalidraw/excalidraw/types";
import type { ReactElement } from "react";
import { useCallback } from "react";
import { ConflictNotice } from "@/components/ConflictNotice";
import { InvalidDiskBanner } from "@/components/InvalidDiskBanner";
import { SyncStatusBadge } from "@/components/SyncStatusBadge";
import { configureExcalidrawAssetPath } from "@/excalidrawAssets";
import { useSelectionReporter } from "@/selection/useSelectionReporter";
import { useFileSync } from "@/sync/useFileSync";

export function ExcalidrawEditor(): ReactElement {
  configureExcalidrawAssetPath();
  const {
    loadInitialData,
    handleChange,
    attachAPI,
    dismissConflictNotice,
    forceOverwrite,
    store,
  } = useFileSync();
  const reportSelection = useSelectionReporter();
  const onChange = useCallback(
    (
      elements: readonly OrderedExcalidrawElement[],
      appState: AppState,
      files: BinaryFiles,
    ) => {
      handleChange(elements, appState, files);
      reportSelection(appState);
    },
    [handleChange, reportSelection],
  );
  const renderTopRightUI = useCallback(
    () => <SyncStatusBadge store={store} />,
    [store],
  );
  return (
    <div
      className="relative h-dvh w-screen overflow-hidden"
      data-testid="excalidraw-container"
    >
      <Excalidraw
        initialData={loadInitialData}
        onChange={onChange}
        excalidrawAPI={attachAPI}
        renderTopRightUI={renderTopRightUI}
      >
        <ConflictNotice store={store} onDismiss={dismissConflictNotice} />
        <InvalidDiskBanner store={store} onOverwrite={forceOverwrite} />
      </Excalidraw>
    </div>
  );
}

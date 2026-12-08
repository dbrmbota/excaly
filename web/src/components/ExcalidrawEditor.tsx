import { Excalidraw } from "@excalidraw/excalidraw";
import type { ReactElement } from "react";
import { useCallback } from "react";
import { SyncStatusBadge } from "@/components/SyncStatusBadge";
import { configureExcalidrawAssetPath } from "@/excalidrawAssets";
import { useFileSync } from "@/sync/useFileSync";

export function ExcalidrawEditor(): ReactElement {
  configureExcalidrawAssetPath();
  const { loadInitialData, handleChange, attachAPI, store } = useFileSync();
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
        onChange={handleChange}
        excalidrawAPI={attachAPI}
        renderTopRightUI={renderTopRightUI}
      />
    </div>
  );
}

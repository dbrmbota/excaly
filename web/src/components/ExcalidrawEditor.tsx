import { Excalidraw } from "@excalidraw/excalidraw";
import type { ReactElement } from "react";
import { useCallback } from "react";
import { ConflictNotice } from "@/components/ConflictNotice";
import { InvalidDiskBanner } from "@/components/InvalidDiskBanner";
import { SyncStatusBadge } from "@/components/SyncStatusBadge";
import { configureExcalidrawAssetPath } from "@/excalidrawAssets";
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
      >
        <ConflictNotice store={store} onDismiss={dismissConflictNotice} />
        <InvalidDiskBanner store={store} onOverwrite={forceOverwrite} />
      </Excalidraw>
    </div>
  );
}

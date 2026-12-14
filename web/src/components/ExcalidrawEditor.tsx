import { Excalidraw } from "@excalidraw/excalidraw";
import type { OrderedExcalidrawElement } from "@excalidraw/excalidraw/element/types";
import type { AppState, BinaryFiles } from "@excalidraw/excalidraw/types";
import type { ReactElement } from "react";
import { useCallback, useEffect, useMemo, useRef } from "react";
import { ConflictNotice } from "@/components/ConflictNotice";
import { InvalidDiskBanner } from "@/components/InvalidDiskBanner";
import { SyncStatusBadge } from "@/components/SyncStatusBadge";
import type { RenderNotificationHandler } from "@/events/stream";
import { createEventStream } from "@/events/stream";
import { configureExcalidrawAssetPath } from "@/excalidrawAssets";
import { createLiveRenderHandler } from "@/render/live";
import { useSelectionReporter } from "@/selection/useSelectionReporter";
import { createSyncApiClient } from "@/sync/api";
import { useFileSync } from "@/sync/useFileSync";

export interface ExcalidrawEditorProps {
  readonly onRender?: RenderNotificationHandler;
}

export function ExcalidrawEditor({
  onRender,
}: ExcalidrawEditorProps = {}): ReactElement {
  configureExcalidrawAssetPath();
  const streamRef = useRef<ReturnType<typeof createEventStream> | null>(null);
  if (streamRef.current === null) {
    streamRef.current = createEventStream(
      onRender ?? createLiveRenderHandler(),
    );
  }
  const stream = streamRef.current;
  useEffect(() => () => stream.stop(), [stream]);
  const syncApi = useMemo(
    () => createSyncApiClient(undefined, stream),
    [stream],
  );
  const {
    loadInitialData,
    handleChange,
    attachAPI,
    dismissConflictNotice,
    forceOverwrite,
    store,
  } = useFileSync(syncApi);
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

import { Excalidraw } from "@excalidraw/excalidraw";
import type { OrderedExcalidrawElement } from "@excalidraw/excalidraw/element/types";
import type {
  AppState,
  BinaryFiles,
  ExcalidrawImperativeAPI,
  UIAppState,
} from "@excalidraw/excalidraw/types";
import type { ReactElement, KeyboardEvent as ReactKeyboardEvent } from "react";
import { useCallback, useEffect, useMemo, useRef } from "react";
import { ConflictNotice } from "@/components/ConflictNotice";
import { InvalidDiskBanner } from "@/components/InvalidDiskBanner";
import { SyncStatusPlacement } from "@/components/SyncStatusPlacement";
import type { RenderNotificationHandler } from "@/events/stream";
import { createEventStream } from "@/events/stream";
import { configureExcalidrawAssetPath } from "@/excalidrawAssets";
import { createLiveRenderHandler } from "@/render/live";
import { createReviewApi } from "@/review/api";
import { createReviewCanvas, type ReviewCanvasAdapter } from "@/review/canvas";
import { NotesTrigger } from "@/review/NotesTrigger";
import { ReviewSidebar } from "@/review/ReviewSidebar";
import { createReviewStore, type ReviewStore } from "@/review/store";
import { useSelectionReporter } from "@/selection/useSelectionReporter";
import { createSyncApiClient } from "@/sync/api";
import { useFileSync } from "@/sync/useFileSync";

const BLOCKED_SHORTCUT_SELECTOR =
  'button, a[href], input, textarea, select, [contenteditable=""], [contenteditable="true"], [role="button"], [role="menuitem"], [role="option"], [role="tab"], [role="dialog"], [role="alertdialog"], [role="menu"], [aria-modal="true"], .excalidraw-modal-container, .Modal';

function isBlockedShortcutTarget(target: EventTarget | null): boolean {
  if (!(target instanceof Element)) {
    return false;
  }
  if (target.closest(BLOCKED_SHORTCUT_SELECTOR)) {
    return true;
  }
  return target instanceof HTMLElement && target.isContentEditable;
}

export interface ExcalidrawEditorProps {
  readonly onRender?: RenderNotificationHandler;
}

export function ExcalidrawEditor({
  onRender,
}: ExcalidrawEditorProps = {}): ReactElement {
  configureExcalidrawAssetPath();
  const canvasRef = useRef<ReviewCanvasAdapter | null>(null);
  if (canvasRef.current === null) {
    canvasRef.current = createReviewCanvas();
  }
  const canvas = canvasRef.current;

  const reviewStoreRef = useRef<ReviewStore | null>(null);
  if (reviewStoreRef.current === null) {
    reviewStoreRef.current = createReviewStore({
      api: createReviewApi(),
      canvas,
    });
  }
  const reviewStore = reviewStoreRef.current;

  const streamRef = useRef<ReturnType<typeof createEventStream> | null>(null);
  if (streamRef.current === null) {
    streamRef.current = createEventStream(
      onRender ?? createLiveRenderHandler(),
      undefined,
      reviewStore,
    );
  }
  const stream = streamRef.current;

  const editorApiRef = useRef<ExcalidrawImperativeAPI | null>(null);

  useEffect(() => {
    reviewStore.activate();
    if (editorApiRef.current !== null) {
      canvas.attach(editorApiRef.current);
    }
    return () => {
      canvas.detach();
      stream.stop();
      reviewStore.deactivate();
    };
  }, [canvas, reviewStore, stream]);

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

  const handleExcalidrawAPI = useCallback(
    (api: ExcalidrawImperativeAPI) => {
      editorApiRef.current = api;
      canvas.attach(api);
      attachAPI(api);
    },
    [attachAPI, canvas],
  );

  const onChange = useCallback(
    (
      elements: readonly OrderedExcalidrawElement[],
      appState: AppState,
      files: BinaryFiles,
    ) => {
      handleChange(elements, appState, files);
      reportSelection(appState);
      reviewStore.syncScene(elements, appState);
    },
    [handleChange, reportSelection, reviewStore],
  );

  const toggleNotes = useCallback(() => {
    canvas.setNotesOpen();
  }, [canvas]);

  const handleKeyDownCapture = useCallback(
    (event: ReactKeyboardEvent<HTMLDivElement>) => {
      if (
        event.defaultPrevented ||
        event.repeat ||
        event.metaKey ||
        event.ctrlKey ||
        event.altKey ||
        event.shiftKey ||
        event.nativeEvent.isComposing ||
        event.keyCode === 229 ||
        event.key.toLowerCase() !== "n"
      ) {
        return;
      }
      if (
        isBlockedShortcutTarget(event.target) ||
        isBlockedShortcutTarget(document.activeElement) ||
        !canvas.canHandleShortcut()
      ) {
        return;
      }
      event.preventDefault();
      event.stopPropagation();
      reviewStore.startCompose({ fromShortcut: true });
    },
    [canvas, reviewStore],
  );

  const renderTopRightUI = useCallback(
    (isMobile: boolean, appState: UIAppState) => (
      <NotesTrigger
        store={reviewStore}
        appState={appState}
        isMobile={isMobile}
        onToggle={toggleNotes}
      />
    ),
    [reviewStore, toggleNotes],
  );

  return (
    <div
      className="relative h-dvh w-screen overflow-hidden"
      data-testid="excalidraw-container"
      onKeyDownCapture={handleKeyDownCapture}
    >
      <Excalidraw
        initialData={loadInitialData}
        onChange={onChange}
        excalidrawAPI={handleExcalidrawAPI}
        renderTopRightUI={renderTopRightUI}
      >
        <ReviewSidebar store={reviewStore} />
        <SyncStatusPlacement store={store} />
        <ConflictNotice store={store} onDismiss={dismissConflictNotice} />
        <InvalidDiskBanner store={store} onOverwrite={forceOverwrite} />
      </Excalidraw>
    </div>
  );
}

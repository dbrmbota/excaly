import { Footer, useDevice } from "@excalidraw/excalidraw";
import type { ReactElement } from "react";
import { SyncStatusBadge } from "@/components/SyncStatusBadge";
import type { SyncSnapshotStore } from "@/sync/controller";

interface SyncStatusPlacementProps {
  readonly store: SyncSnapshotStore;
}

export function SyncStatusPlacement({
  store,
}: SyncStatusPlacementProps): ReactElement {
  const device = useDevice();
  if (device.editor.isMobile) {
    return (
      <div
        data-testid="sync-status-mobile-overlay"
        className="pointer-events-none absolute right-[calc(0.875rem+var(--sar,0px))] bottom-[calc(4.75rem+var(--sab,0px))] z-[var(--zIndex-layerUI,4)] flex items-center"
      >
        <SyncStatusBadge store={store} />
      </div>
    );
  }
  return (
    <Footer>
      <div
        data-testid="sync-status-footer"
        className="pointer-events-none mr-[0.6rem] ml-auto flex h-[var(--lg-button-size)] items-center"
      >
        <SyncStatusBadge store={store} />
      </div>
    </Footer>
  );
}

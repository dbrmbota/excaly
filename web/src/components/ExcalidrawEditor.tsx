import { Excalidraw } from "@excalidraw/excalidraw";
import type { ReactElement } from "react";
import { configureExcalidrawAssetPath } from "@/excalidrawAssets";
import { useFileSync } from "@/sync/useFileSync";

export function ExcalidrawEditor(): ReactElement {
  configureExcalidrawAssetPath();
  const { loadInitialData, handleChange, attachAPI } = useFileSync();
  return (
    <div
      className="relative h-dvh w-screen overflow-hidden"
      data-testid="excalidraw-container"
    >
      <Excalidraw
        initialData={loadInitialData}
        onChange={handleChange}
        excalidrawAPI={attachAPI}
      />
    </div>
  );
}

import { Excalidraw } from "@excalidraw/excalidraw";
import type { ReactElement } from "react";
import { configureExcalidrawAssetPath } from "@/excalidrawAssets";

export function ExcalidrawEditor(): ReactElement {
  configureExcalidrawAssetPath();
  return (
    <div
      className="relative h-dvh w-screen overflow-hidden"
      data-testid="excalidraw-container"
    >
      <Excalidraw />
    </div>
  );
}

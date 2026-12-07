export const EXCALIDRAW_ASSET_PATH = "/bundle/excalidraw/";

export function configureExcalidrawAssetPath(): string {
  window.EXCALIDRAW_ASSET_PATH ??= EXCALIDRAW_ASSET_PATH;
  return EXCALIDRAW_ASSET_PATH;
}

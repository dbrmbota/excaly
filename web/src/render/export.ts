import {
  exportToBlob,
  exportToSvg,
  getNonDeletedElements,
  restore,
} from "@excalidraw/excalidraw";
import type { ImportedDataState } from "@excalidraw/excalidraw/data/types";
import type { AppState } from "@excalidraw/excalidraw/types";
import { configureExcalidrawAssetPath } from "@/excalidrawAssets";
import { selectForExport } from "./select";

export const MAX_PNG_AXIS = 16_384;
export const MAX_PNG_AREA = 16_777_216;

export interface RenderOptions {
  readonly format: "png" | "svg";
  readonly frame?: string;
  readonly elementIds?: readonly string[];
  readonly scale: number;
  readonly background: "scene" | "transparent";
}

export interface RenderInput {
  readonly scene: Record<string, unknown>;
  readonly options: RenderOptions;
}

export interface ExportedImage {
  readonly blob: Blob;
  readonly width: number;
  readonly height: number;
}

export async function exportScene({
  scene,
  options,
}: RenderInput): Promise<ExportedImage> {
  configureExcalidrawAssetPath();
  await document.fonts.ready;

  const data = restore(scene as ImportedDataState, null, null, {
    repairBindings: true,
  });
  const { elements, exportingFrame } = selectForExport(
    getNonDeletedElements(data.elements),
    options,
  );
  const appState = {
    ...data.appState,
    exportBackground: options.background === "scene",
    exportEmbedScene: false,
    exportWithDarkMode: false,
    exportScale: options.scale,
  };

  if (options.format === "svg") {
    return exportSvg(elements, appState, data.files, exportingFrame);
  }
  return exportPng(
    elements,
    appState,
    data.files,
    exportingFrame,
    options.scale,
  );
}

type Selected = ReturnType<typeof selectForExport>;

async function exportSvg(
  elements: Selected["elements"],
  appState: Partial<AppState>,
  files: ReturnType<typeof restore>["files"],
  exportingFrame: Selected["exportingFrame"],
): Promise<ExportedImage> {
  const svg = await exportToSvg({
    elements,
    appState,
    files,
    exportingFrame,
    renderEmbeddables: false,
  });
  const width = Number(svg.getAttribute("width"));
  const height = Number(svg.getAttribute("height"));
  if (!isPositiveFinite(width) || !isPositiveFinite(height)) {
    throw new Error("SVG export produced invalid dimensions");
  }
  const markup = new XMLSerializer().serializeToString(svg);
  return {
    blob: new Blob([markup], { type: "image/svg+xml" }),
    width,
    height,
  };
}

async function exportPng(
  elements: Selected["elements"],
  appState: Partial<AppState>,
  files: ReturnType<typeof restore>["files"],
  exportingFrame: Selected["exportingFrame"],
  scale: number,
): Promise<ExportedImage> {
  const reported: PngSize[] = [];
  const blob = await exportToBlob({
    elements,
    appState,
    files,
    exportingFrame,
    mimeType: "image/png",
    // maxWidthOrHeight would override these dimensions, so it stays unset.
    getDimensions: (width: number, height: number) => {
      const size = scaledPngSize(width, height, scale);
      reported.push(size);
      return { ...size, scale };
    },
  });
  const size = reported[0];
  if (size === undefined) {
    throw new Error("PNG export did not report dimensions");
  }
  return { blob, ...size };
}

interface PngSize {
  readonly width: number;
  readonly height: number;
}

function scaledPngSize(width: number, height: number, scale: number): PngSize {
  const scaledWidth = Math.trunc(width * scale);
  const scaledHeight = Math.trunc(height * scale);
  if (!isPositiveFinite(scaledWidth) || !isPositiveFinite(scaledHeight)) {
    throw new Error(`PNG size ${scaledWidth} × ${scaledHeight} is not valid`);
  }
  if (
    scaledWidth > MAX_PNG_AXIS ||
    scaledHeight > MAX_PNG_AXIS ||
    scaledWidth * scaledHeight > MAX_PNG_AREA
  ) {
    throw new Error(
      `PNG size ${scaledWidth} × ${scaledHeight} exceeds the limit (${MAX_PNG_AXIS} per side, ${MAX_PNG_AREA} pixels); crop with --frame or --elements, lower --scale, or use SVG output`,
    );
  }
  return { width: scaledWidth, height: scaledHeight };
}

function isPositiveFinite(value: number): boolean {
  return Number.isFinite(value) && value > 0;
}

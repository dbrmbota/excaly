import { getNonDeletedElements, restoreElements } from "@excalidraw/excalidraw";
import type {
  ExcalidrawFrameLikeElement,
  NonDeletedExcalidrawElement,
} from "@excalidraw/excalidraw/element/types";

export interface CropOptions {
  readonly frame?: string;
  readonly elementIds?: readonly string[];
}

export interface ExportSelection {
  readonly elements: readonly NonDeletedExcalidrawElement[];
  readonly exportingFrame: ExcalidrawFrameLikeElement | null;
}

function isFrameLike(
  element: NonDeletedExcalidrawElement,
): element is NonDeletedExcalidrawElement & ExcalidrawFrameLikeElement {
  return element.type === "frame" || element.type === "magicframe";
}

export function selectForExport(
  elements: readonly NonDeletedExcalidrawElement[],
  options: CropOptions,
): ExportSelection {
  const elementIds = options.elementIds ?? [];
  if (options.frame !== undefined && elementIds.length > 0) {
    throw new Error("frame and elementIds cannot be combined");
  }
  if (options.frame !== undefined) {
    return { elements, exportingFrame: findFrame(elements, options.frame) };
  }
  if (elementIds.length > 0) {
    return {
      elements: cropElements(elements, elementIds),
      exportingFrame: null,
    };
  }
  return { elements, exportingFrame: null };
}

// Mirrors the Go inspector: exact ID first, then a unique trimmed case-insensitive name.
function findFrame(
  elements: readonly NonDeletedExcalidrawElement[],
  query: string,
): ExcalidrawFrameLikeElement {
  const frames = elements.filter(isFrameLike);
  const byId = frames.find((frame) => frame.id === query);
  if (byId) {
    return byId;
  }
  const wanted = query.trim().toLowerCase();
  const matches =
    wanted === ""
      ? []
      : frames.filter(
          (frame) => (frame.name ?? "").trim().toLowerCase() === wanted,
        );
  if (matches.length === 0) {
    throw new Error(`frame "${query}" not found`);
  }
  if (matches.length > 1) {
    throw new Error(
      `frame "${query}" is ambiguous (${matches.length} matches); specify frame ID`,
    );
  }
  return matches[0];
}

function cropElements(
  elements: readonly NonDeletedExcalidrawElement[],
  elementIds: readonly string[],
): readonly NonDeletedExcalidrawElement[] {
  const live = new Map(elements.map((element) => [element.id, element]));
  const missing = elementIds.filter((id) => !live.has(id));
  if (missing.length > 0) {
    throw new Error(`elements not found: ${missing.join(", ")}`);
  }

  const requested = new Set(elementIds);
  const included = new Set(requested);
  for (const id of requested) {
    for (const binding of live.get(id)?.boundElements ?? []) {
      if (binding.type === "text" && live.has(binding.id)) {
        included.add(binding.id);
      }
    }
  }
  for (const element of elements) {
    if (
      element.type === "text" &&
      element.containerId !== null &&
      requested.has(element.containerId)
    ) {
      included.add(element.id);
    }
  }

  const subset = elements.filter((element) => included.has(element.id));
  // Drops bindings, container and frame references to elements outside the crop.
  return getNonDeletedElements(
    restoreElements(subset, null, { repairBindings: true }),
  );
}

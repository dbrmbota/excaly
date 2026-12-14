import { getNonDeletedElements, restoreElements } from "@excalidraw/excalidraw";
import type { NonDeletedExcalidrawElement } from "@excalidraw/excalidraw/element/types";

export type RawElement = Record<string, unknown>;

export function rawElement(
  type: string,
  id: string,
  extra: RawElement = {},
): RawElement {
  return {
    id,
    type,
    x: 0,
    y: 0,
    width: 100,
    height: 50,
    angle: 0,
    strokeColor: "#1e1e1e",
    backgroundColor: "transparent",
    fillStyle: "solid",
    strokeWidth: 2,
    strokeStyle: "solid",
    roughness: 1,
    opacity: 100,
    groupIds: [],
    frameId: null,
    roundness: null,
    seed: 1,
    version: 1,
    versionNonce: 1,
    isDeleted: false,
    boundElements: null,
    updated: 1,
    link: null,
    locked: false,
    ...extra,
  };
}

export function rawText(
  id: string,
  text: string,
  extra: RawElement = {},
): RawElement {
  return rawElement("text", id, {
    text,
    originalText: text,
    fontSize: 20,
    fontFamily: 5,
    textAlign: "center",
    verticalAlign: "middle",
    containerId: null,
    autoResize: true,
    lineHeight: 1.25,
    ...extra,
  });
}

export function restored(
  elements: readonly RawElement[],
): readonly NonDeletedExcalidrawElement[] {
  return getNonDeletedElements(
    restoreElements(elements as never, null, { repairBindings: true }),
  );
}

export function ids(elements: readonly { id: string }[]): string[] {
  return elements.map((element) => element.id);
}

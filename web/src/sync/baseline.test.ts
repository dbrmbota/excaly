import type { RestoredDataState } from "@excalidraw/excalidraw/data/restore";
import type {
  FileId,
  OrderedExcalidrawElement,
} from "@excalidraw/excalidraw/element/types";
import type {
  AppState,
  BinaryFileData,
  BinaryFiles,
  DataURL,
} from "@excalidraw/excalidraw/types";
import { describe, expect, it } from "vitest";
import {
  extractBaseline,
  isSameBaseline,
  restoreScene,
  serializeScene,
} from "@/sync/baseline";

type Input = {
  elements: readonly OrderedExcalidrawElement[];
  appState: AppState;
  files: BinaryFiles;
};

function restoreOk(raw: unknown): RestoredDataState {
  const result = restoreScene(raw);
  if (!result.ok) {
    throw new Error(result.error);
  }
  return result.scene;
}

function toInput(scene: RestoredDataState): Input {
  return {
    elements: scene.elements,
    appState: scene.appState as AppState,
    files: scene.files,
  };
}

function baselineOf(input: Input) {
  return extractBaseline(input.elements, input.appState, input.files);
}

function serialize(input: Input): string {
  return serializeScene(input.elements, input.appState, input.files);
}

function restoredElement(
  raw: Record<string, unknown>,
): OrderedExcalidrawElement {
  return restoreOk({ elements: [raw], appState: {}, files: {} }).elements[0];
}

function touched(
  element: OrderedExcalidrawElement,
  patch: Partial<OrderedExcalidrawElement>,
): OrderedExcalidrawElement {
  return {
    ...element,
    ...patch,
    version: element.version + 1,
    versionNonce: element.versionNonce + 1,
  } as OrderedExcalidrawElement;
}

function withElements(
  input: Input,
  elements: readonly OrderedExcalidrawElement[],
): Input {
  return { ...input, elements };
}

function rectangle(id: string): Record<string, unknown> {
  return { id, type: "rectangle", x: 0, y: 0, width: 100, height: 50 };
}

function image(id: string, fileId: string): Record<string, unknown> {
  return {
    id,
    type: "image",
    fileId,
    status: "saved",
    x: 200,
    y: 0,
    width: 100,
    height: 50,
    scale: [1, 1],
  };
}

function pngFile(
  id: string,
  dataURL = "data:image/png;base64,AAAA",
): BinaryFileData {
  return {
    id: id as FileId,
    mimeType: "image/png",
    dataURL: dataURL as DataURL,
    created: 1,
    lastRetrieved: 1,
  };
}

function ephemeralChanges(appState: AppState): AppState {
  return {
    ...appState,
    scrollX: 40,
    scrollY: 80,
    zoom: { value: 2 } as AppState["zoom"],
    selectedElementIds: { r1: true },
    theme: "dark",
    activeTool: { ...appState.activeTool, locked: !appState.activeTool.locked },
  };
}

const baseRaw = {
  elements: [rectangle("r1")],
  appState: { viewBackgroundColor: "#ffffff" },
  files: {},
};

describe("restoreScene", () => {
  it("normalizes a valid scene idempotently", () => {
    const once = restoreOk(baseRaw);
    const twice = restoreOk(JSON.parse(serialize(toInput(once))));
    expect(serialize(toInput(twice))).toBe(serialize(toInput(once)));
  });

  it("returns ok false instead of throwing for un-restorable input", () => {
    expect(restoreScene({ elements: "bad" })).toEqual({
      ok: false,
      error: expect.any(String),
    });
  });
});

describe("baseline ephemeral appState", () => {
  it("keeps the baseline and omits ephemeral keys from the serialized scene", () => {
    const before = toInput(restoreOk(baseRaw));
    const after: Input = {
      ...before,
      appState: ephemeralChanges(before.appState),
    };
    expect(isSameBaseline(baselineOf(before), baselineOf(after))).toBe(true);

    const serialized = JSON.parse(serialize(after));
    for (const key of [
      "scrollX",
      "scrollY",
      "zoom",
      "selectedElementIds",
      "theme",
      "activeTool",
    ]) {
      expect(serialized.appState).not.toHaveProperty(key);
    }
  });
});

describe("baseline persisted appState", () => {
  it.each([
    ["viewBackgroundColor", "#000000"],
    ["gridSize", 40],
    ["gridStep", 10],
    ["gridModeEnabled", true],
  ] as const)("a %s change flips the baseline", (key, value) => {
    const before = toInput(restoreOk(baseRaw));
    const after: Input = {
      ...before,
      appState: { ...before.appState, [key]: value } as AppState,
    };
    expect(isSameBaseline(baselineOf(before), baselineOf(after))).toBe(false);
  });
});

describe("baseline elements", () => {
  function baseInput(): Input {
    return toInput(restoreOk(baseRaw));
  }

  it("adding a non-deleted element flips the baseline", () => {
    const before = baseInput();
    const after = withElements(before, [
      ...before.elements,
      restoredElement(rectangle("r2")),
    ]);
    expect(isSameBaseline(baselineOf(before), baselineOf(after))).toBe(false);
  });

  it("editing a non-deleted element flips the baseline", () => {
    const before = baseInput();
    const [rect] = before.elements;
    const after = withElements(before, [touched(rect, { x: 25 })]);
    expect(isSameBaseline(baselineOf(before), baselineOf(after))).toBe(false);
  });

  it("deleting a non-deleted element flips the baseline", () => {
    const before = baseInput();
    const [rect] = before.elements;
    const after = withElements(before, [touched(rect, { isDeleted: true })]);
    expect(isSameBaseline(baselineOf(before), baselineOf(after))).toBe(false);
  });

  it("restoring a deleted element flips the baseline", () => {
    const before = baseInput();
    const [rect] = before.elements;
    const deleted = withElements(before, [touched(rect, { isDeleted: true })]);
    const restored = withElements(deleted, [
      touched(deleted.elements[0], { isDeleted: false }),
    ]);
    expect(isSameBaseline(baselineOf(deleted), baselineOf(restored))).toBe(
      false,
    );
  });

  it("adding a tombstone does not flip the baseline", () => {
    const before = baseInput();
    const tombstone = restoredElement({ ...rectangle("r2"), isDeleted: true });
    const after = withElements(before, [...before.elements, tombstone]);
    expect(isSameBaseline(baselineOf(before), baselineOf(after))).toBe(true);
  });

  it("editing a tombstone does not flip the baseline", () => {
    const before = baseInput();
    const tombstone = restoredElement({ ...rectangle("r2"), isDeleted: true });
    const withTombstone = withElements(before, [...before.elements, tombstone]);
    const after = withElements(withTombstone, [
      ...before.elements,
      touched(tombstone, { x: 99 }),
    ]);
    expect(isSameBaseline(baselineOf(withTombstone), baselineOf(after))).toBe(
      true,
    );
  });
});

describe("baseline referenced files", () => {
  function imageInput(): Input {
    const before = toInput(restoreOk(baseRaw));
    return withElements(before, [
      ...before.elements,
      restoredElement(image("i1", "f1")),
    ]);
  }

  it("adding a referenced file flips the baseline", () => {
    const withImage = imageInput();
    const after: Input = { ...withImage, files: { f1: pngFile("f1") } };
    expect(isSameBaseline(baselineOf(withImage), baselineOf(after))).toBe(
      false,
    );
  });

  it("updating a referenced file flips the baseline", () => {
    const withImage = imageInput();
    const original: Input = { ...withImage, files: { f1: pngFile("f1") } };
    const after: Input = {
      ...withImage,
      files: { f1: pngFile("f1", "data:image/png;base64,BBBB") },
    };
    expect(isSameBaseline(baselineOf(original), baselineOf(after))).toBe(false);
  });

  it("changing lastRetrieved does not flip the baseline", () => {
    const withImage = imageInput();
    const original: Input = { ...withImage, files: { f1: pngFile("f1") } };
    const after: Input = {
      ...withImage,
      files: { f1: { ...pngFile("f1"), lastRetrieved: 999 } },
    };
    expect(isSameBaseline(baselineOf(original), baselineOf(after))).toBe(true);
  });

  it("adding an orphan file does not flip the baseline", () => {
    const withImage = imageInput();
    const original: Input = { ...withImage, files: { f1: pngFile("f1") } };
    const after: Input = {
      ...withImage,
      files: { f1: pngFile("f1"), f2: pngFile("f2") },
    };
    expect(isSameBaseline(baselineOf(original), baselineOf(after))).toBe(true);
  });
});

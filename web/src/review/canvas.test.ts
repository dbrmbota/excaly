import { CaptureUpdateAction } from "@excalidraw/excalidraw";
import type { ExcalidrawElement } from "@excalidraw/excalidraw/element/types";
import type {
  AppState,
  ExcalidrawImperativeAPI,
} from "@excalidraw/excalidraw/types";
import { describe, expect, it, vi } from "vitest";
import {
  createReviewCanvas,
  describeElements,
  extractSelectedIds,
  NOTES_SIDEBAR_NAME,
} from "@/review/canvas";

function rect(
  id: string,
  extra: Partial<ExcalidrawElement> = {},
): ExcalidrawElement {
  return {
    id,
    type: "rectangle",
    x: 0,
    y: 0,
    width: 100,
    height: 60,
    isDeleted: false,
    boundElements: null,
    ...extra,
  } as unknown as ExcalidrawElement;
}

function textEl(
  id: string,
  text: string,
  extra: Partial<ExcalidrawElement> = {},
): ExcalidrawElement {
  return {
    id,
    type: "text",
    x: 10,
    y: 10,
    width: 80,
    height: 20,
    text,
    originalText: text,
    containerId: null,
    isDeleted: false,
    ...extra,
  } as unknown as ExcalidrawElement;
}

function frameEl(
  id: string,
  name: string,
  extra: Partial<ExcalidrawElement> = {},
): ExcalidrawElement {
  return {
    id,
    type: "frame",
    x: 0,
    y: 0,
    width: 300,
    height: 200,
    name,
    isDeleted: false,
    ...extra,
  } as unknown as ExcalidrawElement;
}

describe("describeElements", () => {
  it("resolves live text, bound labels, frame names, duplicate labels, unlabeled types, and omits deleted/missing IDs", () => {
    const elements: ExcalidrawElement[] = [
      rect("r1", { boundElements: [{ id: "t1", type: "text" }] }),
      textEl("t1", "Auth", { containerId: "r1" }),
      rect("r2", { boundElements: [{ id: "t2", type: "text" }] }),
      textEl("t2", "Auth", { containerId: null }),
      textEl("t3", "Standalone heading"),
      frameEl("f1", "Checkout Flow"),
      rect("r3"),
      rect("deleted-el", { isDeleted: true }),
    ];

    const labels = describeElements(elements, [
      "r1",
      "r2",
      "t3",
      "f1",
      "r3",
      "deleted-el",
      "missing-el",
    ]);

    expect(labels.get("r1")).toEqual({ type: "rectangle", label: "Auth" });
    expect(labels.get("r2")).toEqual({ type: "rectangle", label: "Auth" });
    expect(labels.get("t3")).toEqual({
      type: "text",
      label: "Standalone heading",
    });
    expect(labels.get("f1")).toEqual({ type: "frame", label: "Checkout Flow" });
    expect(labels.get("r3")).toEqual({ type: "rectangle" });
    expect(labels.has("deleted-el")).toBe(false);
    expect(labels.has("missing-el")).toBe(false);
  });
});

describe("extractSelectedIds", () => {
  it("returns only own true nonblank keys", () => {
    const proto = { inherited: true };
    const selected = Object.assign(Object.create(proto), {
      r1: true,
      "": true,
      "   ": true,
      r2: false,
      r3: true,
    }) as Record<string, boolean>;

    expect(extractSelectedIds(selected)).toEqual(["r1", "r3"]);
    expect(extractSelectedIds(undefined)).toEqual([]);
  });
});

describe("createReviewCanvas", () => {
  it("toggles and force-opens the notes sidebar only while attached", () => {
    const canvas = createReviewCanvas();
    const toggleSidebar = vi.fn();
    const api = { toggleSidebar } as unknown as ExcalidrawImperativeAPI;

    canvas.setNotesOpen();
    expect(toggleSidebar).not.toHaveBeenCalled();

    canvas.attach(api);
    canvas.setNotesOpen();
    expect(toggleSidebar).toHaveBeenNthCalledWith(1, {
      name: NOTES_SIDEBAR_NAME,
      force: undefined,
    });

    canvas.setNotesOpen(true);
    expect(toggleSidebar).toHaveBeenNthCalledWith(2, {
      name: NOTES_SIDEBAR_NAME,
      force: true,
    });

    canvas.detach();
    canvas.setNotesOpen(false);
    expect(toggleSidebar).toHaveBeenCalledTimes(2);
  });

  it("focuses surviving non-deleted objects with CaptureUpdateAction.NEVER and clears group/linear context without fit flags", () => {
    const r1 = rect("r1");
    const rDeleted = rect("r2", { isDeleted: true });
    const updateScene = vi.fn();
    const scrollToContent = vi.fn();
    const setToast = vi.fn();
    const canvas = createReviewCanvas();
    canvas.attach({
      getSceneElements: () => [r1, rDeleted],
      getAppState: () =>
        ({ selectedElementIds: { r1: true } }) as unknown as AppState,
      updateScene,
      scrollToContent,
      setToast,
      toggleSidebar: vi.fn(),
    } as unknown as ExcalidrawImperativeAPI);

    const partial = canvas.focus(["r1", "r2", "missing"]);
    expect(partial).toEqual({
      focused: ["r1"],
      missing: ["r2", "missing"],
    });
    expect(updateScene).toHaveBeenCalledWith({
      appState: {
        selectedElementIds: { r1: true },
        selectedGroupIds: {},
        editingGroupId: null,
        selectedLinearElement: null,
        editingLinearElement: null,
      },
      captureUpdate: CaptureUpdateAction.NEVER,
    });
    expect(scrollToContent).toHaveBeenCalledWith([r1], { animate: false });

    updateScene.mockClear();
    scrollToContent.mockClear();
    const none = canvas.focus(["r2", "missing"]);
    expect(none).toEqual({ focused: [], missing: ["r2", "missing"] });
    expect(updateScene).not.toHaveBeenCalled();
    expect(scrollToContent).not.toHaveBeenCalled();

    canvas.showSelectionHint();
    expect(setToast).toHaveBeenCalledWith({
      message: "Select an element to add a note",
      closable: true,
    });
  });

  it("gates canvas shortcut during editing, gestures, menus, dialogs, or when detached", () => {
    const canvas = createReviewCanvas();
    expect(canvas.canHandleShortcut()).toBe(false);

    let appState: Partial<AppState> = {};
    canvas.attach({
      getSceneElements: () => [],
      getAppState: () => appState as AppState,
      updateScene: vi.fn(),
      scrollToContent: vi.fn(),
      setToast: vi.fn(),
      toggleSidebar: vi.fn(),
    } as unknown as ExcalidrawImperativeAPI);
    expect(canvas.canHandleShortcut()).toBe(true);

    const blockedStates: Partial<AppState>[] = [
      { editingTextElement: rect("t1") as never },
      { editingLinearElement: { elementId: "a1" } as never },
      { activeEmbeddable: { element: rect("e1") as never, state: "active" } },
      { openMenu: "canvas" },
      { openPopup: "elementBackground" },
      { openDialog: { name: "help" } },
      { newElement: rect("n1") as never },
      { multiElement: rect("m1") as never },
      { selectionElement: rect("s1") as never },
      { resizingElement: rect("rz1") as never },
    ];
    for (const next of blockedStates) {
      appState = next;
      expect(canvas.canHandleShortcut()).toBe(false);
    }

    appState = {};
    expect(canvas.canHandleShortcut()).toBe(true);
  });
});

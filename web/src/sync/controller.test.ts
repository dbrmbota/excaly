import type { OrderedExcalidrawElement } from "@excalidraw/excalidraw/element/types";
import type { AppState, BinaryFiles } from "@excalidraw/excalidraw/types";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { GetFileResult, PutFileResult, SyncApiClient } from "@/sync/api";
import { DEFAULT_SAVE_DEBOUNCE_MS, SyncController } from "@/sync/controller";

type Scene = {
  elements: readonly OrderedExcalidrawElement[];
  appState: AppState;
  files: BinaryFiles;
};

const rawScene = {
  elements: [
    { id: "r1", type: "rectangle", x: 0, y: 0, width: 100, height: 50 },
  ],
  appState: { viewBackgroundColor: "#ffffff" },
  files: {},
};

function fakeApi() {
  return {
    getFile: vi.fn<SyncApiClient["getFile"]>(),
    putFile: vi.fn<SyncApiClient["putFile"]>(),
  };
}

async function loadScene(controller: SyncController): Promise<Scene> {
  const restored = await controller.loadInitialData();
  if (!restored) {
    throw new Error("expected a loaded scene");
  }
  return {
    elements: restored.elements,
    appState: restored.appState as AppState,
    files: restored.files,
  };
}

function emit(controller: SyncController, scene: Scene): void {
  controller.handleChange(scene.elements, scene.appState, scene.files);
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

function moveRect(scene: Scene, x: number): Scene {
  return {
    ...scene,
    elements: scene.elements.map((el) =>
      el.id === "r1" ? touched(el, { x }) : el,
    ),
  };
}

function setBackground(scene: Scene, viewBackgroundColor: string): Scene {
  return { ...scene, appState: { ...scene.appState, viewBackgroundColor } };
}

function panZoomSelect(scene: Scene): Scene {
  return {
    ...scene,
    appState: {
      ...scene.appState,
      scrollX: 120,
      scrollY: -40,
      zoom: { value: 2 } as AppState["zoom"],
      selectedElementIds: { r1: true },
    },
  };
}

describe("SyncController", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("makes no PUT for the initial load, initial onChange, or view-only changes", async () => {
    const api = fakeApi();
    api.getFile.mockResolvedValue({
      kind: "ok",
      revision: 1,
      content: rawScene,
    });
    const controller = new SyncController(api);
    const scene = await loadScene(controller);

    emit(controller, scene);
    emit(controller, panZoomSelect(scene));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS * 3);

    expect(api.putFile).not.toHaveBeenCalled();
  });

  it.each([
    { testDebounceMs: undefined, waitMs: DEFAULT_SAVE_DEBOUNCE_MS },
    { testDebounceMs: 150, waitMs: 150 },
  ])(
    "saves a burst of edits once after $waitMs ms",
    async ({ testDebounceMs, waitMs }) => {
      const api = fakeApi();
      api.getFile.mockResolvedValue({
        kind: "ok",
        revision: 1,
        content: rawScene,
        testDebounceMs,
      });
      api.putFile.mockResolvedValue({ kind: "ok", revision: 2 });
      const controller = new SyncController(api);
      const scene = await loadScene(controller);
      emit(controller, scene);

      const moved = moveRect(scene, 10);
      const edited = setBackground(moved, "#000000");
      emit(controller, moved);
      emit(controller, edited);

      await vi.advanceTimersByTimeAsync(waitMs - 1);
      expect(api.putFile).not.toHaveBeenCalled();
      await vi.advanceTimersByTimeAsync(1);

      expect(api.putFile).toHaveBeenCalledTimes(1);
      const [request] = api.putFile.mock.calls[0];
      expect(request).toMatchObject({ baseRevision: 1, force: false });
      expect(
        JSON.parse(request.serializedContent).appState.viewBackgroundColor,
      ).toBe("#000000");
      expect(controller.getSnapshot()).toMatchObject({
        revision: 2,
        saveStatus: "saved",
      });

      emit(controller, edited);
      await vi.advanceTimersByTimeAsync(1000);
      expect(api.putFile).toHaveBeenCalledTimes(1);
    },
  );

  it("makes no PUT when an edit is reverted to the baseline before the debounce fires", async () => {
    const api = fakeApi();
    api.getFile.mockResolvedValue({
      kind: "ok",
      revision: 1,
      content: rawScene,
    });
    const controller = new SyncController(api);
    const scene = await loadScene(controller);

    emit(controller, scene);
    emit(controller, moveRect(scene, 10));
    emit(controller, scene);
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS * 3);

    expect(api.putFile).not.toHaveBeenCalled();
  });

  it("does not start a concurrent PUT and re-debounces after 200 with the new revision", async () => {
    const api = fakeApi();
    api.getFile.mockResolvedValue({
      kind: "ok",
      revision: 1,
      content: rawScene,
    });
    let resolveFirstPut: (result: PutFileResult) => void = () => {};
    api.putFile
      .mockImplementationOnce(
        () =>
          new Promise<PutFileResult>((resolve) => {
            resolveFirstPut = resolve;
          }),
      )
      .mockResolvedValueOnce({ kind: "ok", revision: 3 });
    const controller = new SyncController(api);
    const scene = await loadScene(controller);
    emit(controller, scene);

    const first = moveRect(scene, 10);
    emit(controller, first);
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
    expect(api.putFile).toHaveBeenCalledTimes(1);

    const second = moveRect(first, 20);
    emit(controller, second);
    await vi.advanceTimersByTimeAsync(1000);
    expect(api.putFile).toHaveBeenCalledTimes(1);

    resolveFirstPut({ kind: "ok", revision: 2 });
    await vi.advanceTimersByTimeAsync(0);
    expect(api.putFile).toHaveBeenCalledTimes(1);

    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
    expect(api.putFile).toHaveBeenCalledTimes(2);
    const [followUp] = api.putFile.mock.calls[1];
    expect(followUp.baseRevision).toBe(2);
    expect(JSON.parse(followUp.serializedContent).elements[0].x).toBe(20);
  });

  it.each([
    [
      "invalid",
      {
        kind: "invalid",
        revision: 1,
        error: "bad json",
      } satisfies GetFileResult,
      "invalid",
    ],
    [
      "load error",
      { kind: "error", status: 500, message: "boom" } satisfies GetFileResult,
      "error",
    ],
    [
      "restore failure",
      {
        kind: "ok",
        revision: 1,
        content: { elements: "bad" },
      } satisfies GetFileResult,
      "invalid",
    ],
  ])(
    "halts auto-save and returns null when the initial load is %s",
    async (_label, loadResult, expectedPhase) => {
      const api = fakeApi();
      api.getFile.mockResolvedValue(loadResult);
      const controller = new SyncController(api);

      const restored = await controller.loadInitialData();
      expect(restored).toBeNull();
      expect(controller.getSnapshot()).toMatchObject({ phase: expectedPhase });

      const edited: Scene = {
        elements: [],
        appState: { viewBackgroundColor: "#000000" } as AppState,
        files: {},
      };
      emit(controller, edited);
      await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS * 3);
      expect(api.putFile).not.toHaveBeenCalled();
    },
  );

  it.each([
    [
      "ok",
      {
        kind: "conflict",
        state: { status: "ok", revision: 5, content: rawScene },
      } satisfies PutFileResult,
      "conflict",
      null,
    ],
    [
      "invalid",
      {
        kind: "conflict",
        state: { status: "invalid", revision: 5, error: "bad scene" },
      } satisfies PutFileResult,
      "invalid",
      "bad scene",
    ],
  ])(
    "halts auto-save on a 409 with an %s server state",
    async (_label, conflict, expectedPhase, expectedDiskError) => {
      const api = fakeApi();
      api.getFile.mockResolvedValue({
        kind: "ok",
        revision: 1,
        content: rawScene,
      });
      api.putFile.mockResolvedValueOnce(conflict);
      const controller = new SyncController(api);
      const scene = await loadScene(controller);
      emit(controller, scene);

      emit(controller, moveRect(scene, 10));
      await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
      expect(api.putFile).toHaveBeenCalledTimes(1);
      expect(controller.getSnapshot()).toMatchObject({
        phase: expectedPhase,
        revision: 5,
        diskError: expectedDiskError,
      });

      emit(controller, moveRect(scene, 30));
      await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS * 3);
      expect(api.putFile).toHaveBeenCalledTimes(1);
    },
  );

  it("keeps the baseline after a non-409 PUT error, does not retry, and saves the next edit", async () => {
    const api = fakeApi();
    api.getFile.mockResolvedValue({
      kind: "ok",
      revision: 1,
      content: rawScene,
    });
    api.putFile
      .mockResolvedValueOnce({
        kind: "error",
        status: 500,
        message: "write failed",
      })
      .mockResolvedValueOnce({ kind: "ok", revision: 2 });
    const controller = new SyncController(api);
    const scene = await loadScene(controller);
    emit(controller, scene);

    emit(controller, moveRect(scene, 10));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
    expect(controller.getSnapshot()).toMatchObject({
      saveStatus: "error",
      lastError: "write failed",
      revision: 1,
    });

    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS * 3);
    expect(api.putFile).toHaveBeenCalledTimes(1);

    emit(controller, scene);
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS * 3);
    expect(api.putFile).toHaveBeenCalledTimes(1);

    emit(controller, moveRect(scene, 30));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
    expect(api.putFile).toHaveBeenCalledTimes(2);
    expect(api.putFile.mock.calls[1][0].baseRevision).toBe(1);
    expect(controller.getSnapshot()).toMatchObject({
      saveStatus: "saved",
      revision: 2,
    });
  });

  it("aborts stale requests on deactivate and ignores their late results on remount", async () => {
    const api = fakeApi();
    let resolveStaleLoad: (result: GetFileResult) => void = () => {};
    api.getFile
      .mockImplementationOnce(
        () =>
          new Promise<GetFileResult>((resolve) => {
            resolveStaleLoad = resolve;
          }),
      )
      .mockResolvedValueOnce({ kind: "ok", revision: 1, content: rawScene });
    api.putFile.mockResolvedValueOnce({ kind: "ok", revision: 2 });
    const controller = new SyncController(api);

    const staleLoad = controller.loadInitialData();
    const staleSignal = api.getFile.mock.calls[0][0];
    controller.deactivate();
    expect(staleSignal?.aborted).toBe(true);

    const scene = await loadScene(controller);
    resolveStaleLoad({ kind: "ok", revision: 9, content: rawScene });
    await expect(staleLoad).resolves.toBeNull();

    emit(controller, scene);
    emit(controller, moveRect(scene, 10));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
    expect(api.putFile).toHaveBeenCalledTimes(1);
    expect(api.putFile.mock.calls[0][0].baseRevision).toBe(1);
    expect(controller.getSnapshot()).toMatchObject({
      revision: 2,
      saveStatus: "saved",
    });
  });
});

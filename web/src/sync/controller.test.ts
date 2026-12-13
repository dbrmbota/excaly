import { CaptureUpdateAction } from "@excalidraw/excalidraw";
import type { OrderedExcalidrawElement } from "@excalidraw/excalidraw/element/types";
import type {
  AppState,
  BinaryFiles,
  ExcalidrawImperativeAPI,
} from "@excalidraw/excalidraw/types";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type {
  GetFileResult,
  InvalidFileState,
  OkFileState,
  PutFileResult,
  SyncApiClient,
  SyncEventHandlers,
} from "@/sync/api";
import {
  DEFAULT_CONFLICT_NOTICE_MS,
  DEFAULT_SAVE_DEBOUNCE_MS,
  DEFAULT_SAVED_SETTLE_MS,
  SyncController,
} from "@/sync/controller";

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

type Subscription = {
  readonly handlers: SyncEventHandlers;
  readonly close: ReturnType<typeof vi.fn>;
};

function fakeApi() {
  const subscriptions: Subscription[] = [];
  const api = {
    getFile: vi.fn<SyncApiClient["getFile"]>(),
    putFile: vi.fn<SyncApiClient["putFile"]>(),
    subscribeEvents: vi.fn<SyncApiClient["subscribeEvents"]>((handlers) => {
      const close = vi.fn();
      subscriptions.push({ handlers, close });
      return { close };
    }),
    subscriptions,
  };
  return api;
}

function events(api: ReturnType<typeof fakeApi>): Subscription {
  const subscription = api.subscriptions.at(-1);
  if (!subscription) {
    throw new Error("expected an SSE subscription");
  }
  return subscription;
}

function emitOpen(api: ReturnType<typeof fakeApi>): void {
  events(api).handlers.onOpen();
}

function emitError(api: ReturnType<typeof fakeApi>, closed: boolean): void {
  events(api).handlers.onError({ closed });
}

function emitScene(api: ReturnType<typeof fakeApi>, state: OkFileState): void {
  events(api).handlers.onScene(state);
}

function emitInvalid(
  api: ReturnType<typeof fakeApi>,
  state: InvalidFileState,
): void {
  events(api).handlers.onInvalid(state);
}

function fakeExcalidrawAPI(files: BinaryFiles = {}) {
  return {
    updateScene: vi.fn(),
    addFiles: vi.fn(),
    getFiles: vi.fn(() => files),
    getSceneElements: vi.fn<() => readonly OrderedExcalidrawElement[]>(
      () => [],
    ),
    getAppState: vi.fn<() => AppState>(() => ({}) as AppState),
  };
}

function attachAPI(
  controller: SyncController,
  api: ReturnType<typeof fakeExcalidrawAPI>,
): void {
  controller.attachAPI(api as unknown as ExcalidrawImperativeAPI);
}

function sceneContent(x: number) {
  return {
    elements: [
      { id: "r1", type: "rectangle", x, y: 0, width: 100, height: 50 },
    ],
    appState: { viewBackgroundColor: "#ffffff" },
    files: {},
  };
}

const remoteWithFile = {
  elements: [
    {
      id: "i1",
      type: "image",
      fileId: "f1",
      status: "saved",
      x: 0,
      y: 0,
      width: 100,
      height: 50,
      scale: [1, 1],
    },
  ],
  appState: {
    viewBackgroundColor: "#000000",
    gridSize: 20,
    gridStep: 5,
    gridModeEnabled: true,
  },
  files: {
    f1: {
      id: "f1",
      mimeType: "image/png",
      dataURL: "data:image/png;base64,AAAA",
      created: 1,
    },
  },
};

function sceneFromUpdate(update: {
  elements: readonly OrderedExcalidrawElement[];
  appState: Partial<AppState>;
}): Scene {
  return {
    elements: update.elements,
    appState: { ...(rawScene.appState as AppState), ...update.appState },
    files: {},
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
    expect(events(api).close).toHaveBeenCalled();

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

describe("SyncController live SSE", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  async function readyController(
    content: Record<string, unknown> = rawScene,
  ): Promise<{
    api: ReturnType<typeof fakeApi>;
    controller: SyncController;
    scene: Scene;
    excal: ReturnType<typeof fakeExcalidrawAPI>;
  }> {
    const api = fakeApi();
    api.getFile.mockResolvedValue({ kind: "ok", revision: 1, content });
    const controller = new SyncController(api);
    const scene = await loadScene(controller);
    const excal = fakeExcalidrawAPI();
    attachAPI(controller, excal);
    emit(controller, scene);
    return { api, controller, scene, excal };
  }

  it("applies a newer SSE scene with addFiles and updateScene, and emits no echo PUTs", async () => {
    const { api, controller, excal } = await readyController();
    excal.updateScene.mockImplementation((update) => {
      emit(controller, sceneFromUpdate(update));
    });

    emitScene(api, { status: "ok", revision: 2, content: remoteWithFile });

    expect(excal.addFiles).toHaveBeenCalledTimes(1);
    expect(excal.addFiles.mock.calls[0][0]).toEqual([
      expect.objectContaining({ id: "f1" }),
    ]);
    expect(excal.updateScene).toHaveBeenCalledTimes(1);
    const update = excal.updateScene.mock.calls[0][0];
    expect(Object.keys(update.appState).sort()).toEqual([
      "gridModeEnabled",
      "gridSize",
      "gridStep",
      "viewBackgroundColor",
    ]);
    expect(update.captureUpdate).toBe(CaptureUpdateAction.NEVER);
    expect(controller.getSnapshot()).toMatchObject({
      phase: "ready",
      revision: 2,
      saveStatus: "idle",
    });

    emit(controller, sceneFromUpdate(update));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS * 3);
    expect(api.putFile).not.toHaveBeenCalled();
  });

  it("ignores SSE revisions at or below the current revision", async () => {
    const { api, excal } = await readyController();

    emitScene(api, { status: "ok", revision: 1, content: sceneContent(50) });
    emitScene(api, { status: "ok", revision: 0, content: sceneContent(60) });

    expect(excal.updateScene).not.toHaveBeenCalled();
  });

  it("buffers and drops the server echo of its own PUT", async () => {
    const { api, controller, scene, excal } = await readyController();
    let resolvePut: (result: PutFileResult) => void = () => {};
    api.putFile.mockImplementationOnce(
      () =>
        new Promise<PutFileResult>((resolve) => {
          resolvePut = resolve;
        }),
    );

    const first = moveRect(scene, 10);
    emit(controller, first);
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
    expect(api.putFile).toHaveBeenCalledTimes(1);

    emitScene(api, { status: "ok", revision: 2, content: sceneContent(10) });
    resolvePut({ kind: "ok", revision: 2 });
    await vi.advanceTimersByTimeAsync(0);

    expect(excal.updateScene).not.toHaveBeenCalled();
    expect(controller.getSnapshot()).toMatchObject({
      revision: 2,
      saveStatus: "saved",
    });

    api.putFile.mockResolvedValueOnce({ kind: "ok", revision: 3 });
    emit(controller, moveRect(first, 20));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
    expect(api.putFile).toHaveBeenCalledTimes(2);
    expect(api.putFile.mock.calls[1][0].baseRevision).toBe(2);
  });

  it("applies a newer external revision once the in-flight PUT settles", async () => {
    const { api, controller, scene, excal } = await readyController();
    let resolvePut: (result: PutFileResult) => void = () => {};
    api.putFile.mockImplementationOnce(
      () =>
        new Promise<PutFileResult>((resolve) => {
          resolvePut = resolve;
        }),
    );

    emit(controller, moveRect(scene, 10));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
    emitScene(api, { status: "ok", revision: 3, content: sceneContent(70) });
    expect(excal.updateScene).not.toHaveBeenCalled();

    resolvePut({ kind: "ok", revision: 2 });
    await vi.advanceTimersByTimeAsync(0);

    expect(excal.updateScene).toHaveBeenCalledTimes(1);
    expect(controller.getSnapshot()).toMatchObject({
      revision: 3,
      saveStatus: "idle",
    });
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS * 3);
    expect(api.putFile).toHaveBeenCalledTimes(1);
  });

  it("buffers SSE while a local edit is pending so the stale PUT still hits 409", async () => {
    const { api, controller, scene, excal } = await readyController();

    emit(controller, moveRect(scene, 10));
    emitScene(api, { status: "ok", revision: 2, content: sceneContent(50) });
    expect(excal.updateScene).not.toHaveBeenCalled();

    api.putFile.mockResolvedValueOnce({
      kind: "conflict",
      state: { status: "ok", revision: 2, content: sceneContent(50) },
    });
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);

    expect(api.putFile).toHaveBeenCalledTimes(1);
    expect(api.putFile.mock.calls[0][0].baseRevision).toBe(1);
    expect(excal.updateScene).toHaveBeenCalledTimes(1);
    expect(controller.getSnapshot()).toMatchObject({
      phase: "ready",
      revision: 2,
      saveStatus: "idle",
      conflictNotice: { id: 1, revision: 2 },
    });
  });

  it("flushes a buffered remote scene when the pending edit reverts to baseline", async () => {
    const { api, controller, scene, excal } = await readyController();

    emit(controller, moveRect(scene, 10));
    emitScene(api, { status: "ok", revision: 2, content: sceneContent(50) });
    emit(controller, scene);

    expect(excal.updateScene).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS * 3);
    expect(api.putFile).not.toHaveBeenCalled();
  });

  it("returns a newer SSE scene that arrives during the initial GET", async () => {
    const api = fakeApi();
    let resolveLoad: (result: GetFileResult) => void = () => {};
    api.getFile.mockImplementationOnce(
      () =>
        new Promise<GetFileResult>((resolve) => {
          resolveLoad = resolve;
        }),
    );
    const controller = new SyncController(api);

    const loading = controller.loadInitialData();
    emitScene(api, { status: "ok", revision: 5, content: sceneContent(90) });
    resolveLoad({ kind: "ok", revision: 1, content: rawScene });

    const restored = await loading;
    expect(restored?.elements[0].x).toBe(90);
    expect(controller.getSnapshot()).toMatchObject({
      phase: "ready",
      revision: 5,
    });
  });

  it("catches up with GET /api/file when the stream opens after the initial load", async () => {
    const api = fakeApi();
    api.getFile
      .mockResolvedValueOnce({ kind: "ok", revision: 1, content: rawScene })
      .mockResolvedValueOnce({
        kind: "ok",
        revision: 3,
        content: sceneContent(60),
      });
    const controller = new SyncController(api);
    await loadScene(controller);
    const excal = fakeExcalidrawAPI();
    attachAPI(controller, excal);

    emitOpen(api);
    await vi.advanceTimersByTimeAsync(0);

    expect(api.getFile).toHaveBeenCalledTimes(2);
    expect(excal.updateScene).toHaveBeenCalledTimes(1);
    expect(controller.getSnapshot()).toMatchObject({ revision: 3 });
  });

  it("flushes an SSE scene that arrives before attachAPI", async () => {
    const api = fakeApi();
    api.getFile.mockResolvedValue({
      kind: "ok",
      revision: 1,
      content: rawScene,
    });
    const controller = new SyncController(api);
    await loadScene(controller);
    const excal = fakeExcalidrawAPI();

    emitScene(api, { status: "ok", revision: 2, content: sceneContent(40) });
    expect(excal.updateScene).not.toHaveBeenCalled();

    attachAPI(controller, excal);
    expect(excal.updateScene).toHaveBeenCalledTimes(1);
  });

  it("reconnects and resyncs missed edits with no PUTs", async () => {
    const api = fakeApi();
    api.getFile
      .mockResolvedValueOnce({ kind: "ok", revision: 1, content: rawScene })
      .mockResolvedValueOnce({
        kind: "ok",
        revision: 4,
        content: sceneContent(80),
      });
    const controller = new SyncController(api);
    await loadScene(controller);
    const excal = fakeExcalidrawAPI();
    attachAPI(controller, excal);

    emitError(api, false);
    expect(controller.getSnapshot().connectionStatus).toBe("reconnecting");

    emitOpen(api);
    await vi.advanceTimersByTimeAsync(0);

    expect(controller.getSnapshot().connectionStatus).toBe("connected");
    expect(api.getFile).toHaveBeenCalledTimes(2);
    expect(excal.updateScene).toHaveBeenCalledTimes(1);
    expect(api.putFile).not.toHaveBeenCalled();
  });

  it("retries a failed save when the reconnect revision is unchanged", async () => {
    const api = fakeApi();
    api.getFile
      .mockResolvedValueOnce({ kind: "ok", revision: 1, content: rawScene })
      .mockResolvedValueOnce({ kind: "ok", revision: 1, content: rawScene });
    api.putFile
      .mockResolvedValueOnce({ kind: "error", status: 500, message: "boom" })
      .mockResolvedValueOnce({ kind: "ok", revision: 2 });
    const controller = new SyncController(api);
    const scene = await loadScene(controller);
    attachAPI(controller, fakeExcalidrawAPI());
    emit(controller, scene);
    emit(controller, moveRect(scene, 10));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
    expect(controller.getSnapshot().saveStatus).toBe("error");

    emitError(api, false);
    emitOpen(api);
    await vi.advanceTimersByTimeAsync(0);
    expect(controller.getSnapshot().saveStatus).toBe("pending");

    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
    expect(api.putFile).toHaveBeenCalledTimes(2);
    expect(api.putFile.mock.calls[1][0].baseRevision).toBe(1);
  });

  it("reloads newer disk state and shows conflict notice on reconnect catch-up GET after a failed PUT", async () => {
    const api = fakeApi();
    api.getFile
      .mockResolvedValueOnce({ kind: "ok", revision: 1, content: rawScene })
      .mockResolvedValueOnce({
        kind: "ok",
        revision: 2,
        content: sceneContent(50),
      });
    api.putFile.mockResolvedValueOnce({
      kind: "error",
      status: 500,
      message: "boom",
    });
    const controller = new SyncController(api);
    const scene = await loadScene(controller);
    const excal = fakeExcalidrawAPI();
    excal.updateScene.mockImplementation((update) => {
      setTimeout(() => emit(controller, sceneFromUpdate(update)), 0);
    });
    attachAPI(controller, excal);
    emit(controller, scene);
    emit(controller, moveRect(scene, 10));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
    expect(controller.getSnapshot().lastError).toBe("boom");

    emitError(api, false);
    emitOpen(api);
    await vi.advanceTimersByTimeAsync(0);

    expect(excal.updateScene).toHaveBeenCalledTimes(1);
    expect(controller.getSnapshot()).toMatchObject({
      phase: "ready",
      revision: 2,
      saveStatus: "idle",
      lastError: null,
      conflictNotice: { id: 1, revision: 2 },
    });
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS * 3);
    expect(api.putFile).toHaveBeenCalledTimes(1);
  });

  it("stops retrying on a permanent stream close", async () => {
    const { api, controller } = await readyController();

    emitError(api, true);

    expect(controller.getSnapshot().connectionStatus).toBe("disconnected");
    expect(events(api).close).toHaveBeenCalled();
  });

  it("halts auto-save on an SSE invalid state while preserving the canvas", async () => {
    const { api, controller, scene, excal } = await readyController();

    emitInvalid(api, {
      status: "invalid",
      revision: 4,
      error: "bad disk",
    });

    expect(controller.getSnapshot()).toMatchObject({
      phase: "invalid",
      revision: 4,
      diskError: "bad disk",
    });
    expect(excal.updateScene).not.toHaveBeenCalled();

    emit(controller, moveRect(scene, 10));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS * 3);
    expect(api.putFile).not.toHaveBeenCalled();
  });

  it("halts auto-save when a remote scene fails to restore", async () => {
    const { api, controller, excal } = await readyController();

    emitScene(api, {
      status: "ok",
      revision: 5,
      content: { elements: "bad" },
    });

    expect(controller.getSnapshot()).toMatchObject({
      phase: "invalid",
      revision: 5,
    });
    expect(excal.updateScene).not.toHaveBeenCalled();
  });

  it("settles Saved back to idle after the settle window", async () => {
    const { api, controller, scene } = await readyController();
    api.putFile.mockResolvedValueOnce({ kind: "ok", revision: 2 });

    emit(controller, moveRect(scene, 10));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
    expect(controller.getSnapshot().saveStatus).toBe("saved");

    await vi.advanceTimersByTimeAsync(DEFAULT_SAVED_SETTLE_MS);
    expect(controller.getSnapshot().saveStatus).toBe("idle");
  });

  it("preserves Saved for pan and zoom during the settle window", async () => {
    const { api, controller, scene } = await readyController();
    api.putFile.mockResolvedValueOnce({ kind: "ok", revision: 2 });
    const moved = moveRect(scene, 10);

    emit(controller, moved);
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
    expect(controller.getSnapshot().saveStatus).toBe("saved");

    emit(controller, {
      ...moved,
      appState: {
        ...moved.appState,
        scrollX: 120,
        scrollY: -40,
        zoom: { value: 2 } as AppState["zoom"],
        selectedElementIds: { r1: true },
      },
    });
    expect(controller.getSnapshot().saveStatus).toBe("saved");

    await vi.advanceTimersByTimeAsync(DEFAULT_SAVED_SETTLE_MS);
    expect(controller.getSnapshot().saveStatus).toBe("idle");
  });

  it("cancels the settle timer when a new edit arrives", async () => {
    const { api, controller, scene } = await readyController();
    api.putFile
      .mockResolvedValueOnce({ kind: "ok", revision: 2 })
      .mockResolvedValueOnce({ kind: "ok", revision: 3 });

    const first = moveRect(scene, 10);
    emit(controller, first);
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
    expect(controller.getSnapshot().saveStatus).toBe("saved");

    await vi.advanceTimersByTimeAsync(1000);
    emit(controller, moveRect(first, 20));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
    expect(controller.getSnapshot().saveStatus).toBe("saved");

    await vi.advanceTimersByTimeAsync(1000);
    expect(controller.getSnapshot().saveStatus).toBe("saved");
  });

  it("ignores late SSE callbacks after deactivate", async () => {
    const { api, controller } = await readyController();
    controller.deactivate();

    expect(() =>
      events(api).handlers.onScene({
        status: "ok",
        revision: 9,
        content: sceneContent(90),
      }),
    ).not.toThrow();
    expect(controller.getSnapshot()).toMatchObject({
      phase: "ready",
      revision: 1,
    });
  });

  it("reloads remote scene on 409 ok with addFiles and updateScene, emits zero echo PUTs, and saves subsequent edits", async () => {
    const { api, controller, scene, excal } = await readyController();
    excal.addFiles.mockImplementation(() => {
      excal.getFiles.mockReturnValue(
        remoteWithFile.files as unknown as BinaryFiles,
      );
    });
    excal.updateScene.mockImplementation((update) => {
      const reloaded: Scene = {
        elements: update.elements,
        appState: { ...(rawScene.appState as AppState), ...update.appState },
        files: excal.getFiles(),
      };
      emit(controller, reloaded);
      setTimeout(() => emit(controller, reloaded), 0);
    });
    api.putFile
      .mockResolvedValueOnce({
        kind: "conflict",
        state: { status: "ok", revision: 2, content: remoteWithFile },
      })
      .mockResolvedValueOnce({ kind: "ok", revision: 3 });

    emit(controller, moveRect(scene, 10));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS * 3);

    expect(api.putFile).toHaveBeenCalledTimes(1);
    expect(excal.addFiles).toHaveBeenCalledTimes(1);
    expect(excal.addFiles.mock.calls[0][0]).toEqual([
      expect.objectContaining({ id: "f1" }),
    ]);
    expect(excal.updateScene).toHaveBeenCalledTimes(1);
    const update = excal.updateScene.mock.calls[0][0];
    expect(Object.keys(update.appState).sort()).toEqual([
      "gridModeEnabled",
      "gridSize",
      "gridStep",
      "viewBackgroundColor",
    ]);
    expect(update.captureUpdate).toBe(CaptureUpdateAction.NEVER);
    expect(controller.getSnapshot()).toMatchObject({
      phase: "ready",
      revision: 2,
      saveStatus: "idle",
      conflictNotice: { id: 1, revision: 2 },
    });

    const reloadedScene: Scene = {
      elements: update.elements,
      appState: { ...(rawScene.appState as AppState), ...update.appState },
      files: excal.getFiles(),
    };
    emit(controller, setBackground(reloadedScene, "#123456"));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);

    expect(api.putFile).toHaveBeenCalledTimes(2);
    expect(api.putFile.mock.calls[1][0].baseRevision).toBe(2);
    expect(controller.getSnapshot()).toMatchObject({
      revision: 3,
      saveStatus: "saved",
    });
  });

  it("discards a second local edit made while PUT is in flight when PUT returns 409 ok", async () => {
    const { api, controller, scene, excal } = await readyController();
    let resolvePut: (result: PutFileResult) => void = () => {};
    api.putFile.mockImplementationOnce(
      () =>
        new Promise<PutFileResult>((resolve) => {
          resolvePut = resolve;
        }),
    );

    const first = moveRect(scene, 10);
    emit(controller, first);
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
    expect(api.putFile).toHaveBeenCalledTimes(1);

    emit(controller, moveRect(first, 25));
    resolvePut({
      kind: "conflict",
      state: { status: "ok", revision: 2, content: sceneContent(80) },
    });
    await vi.advanceTimersByTimeAsync(0);
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS * 3);

    expect(excal.updateScene).toHaveBeenCalledTimes(1);
    expect(excal.updateScene.mock.calls[0][0].elements[0].x).toBe(80);
    expect(api.putFile).toHaveBeenCalledTimes(1);
    expect(controller.getSnapshot()).toMatchObject({
      phase: "ready",
      revision: 2,
      saveStatus: "idle",
      conflictNotice: { id: 1, revision: 2 },
    });
  });

  it("applies a newer SSE scene buffered during an in-flight PUT over an older 409 ok revision", async () => {
    const { api, controller, scene, excal } = await readyController();
    let resolvePut: (result: PutFileResult) => void = () => {};
    api.putFile.mockImplementationOnce(
      () =>
        new Promise<PutFileResult>((resolve) => {
          resolvePut = resolve;
        }),
    );

    emit(controller, moveRect(scene, 10));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);

    emitScene(api, { status: "ok", revision: 3, content: sceneContent(90) });
    resolvePut({
      kind: "conflict",
      state: { status: "ok", revision: 2, content: sceneContent(50) },
    });
    await vi.advanceTimersByTimeAsync(0);

    expect(excal.updateScene).toHaveBeenCalledTimes(1);
    expect(excal.updateScene.mock.calls[0][0].elements[0].x).toBe(90);
    expect(controller.getSnapshot()).toMatchObject({
      phase: "ready",
      revision: 3,
      conflictNotice: { id: 1, revision: 3 },
    });
  });

  it("ignores a duplicate SSE echo arriving after a 409 ok reload", async () => {
    const { api, controller, scene, excal } = await readyController();
    api.putFile.mockResolvedValueOnce({
      kind: "conflict",
      state: { status: "ok", revision: 2, content: sceneContent(50) },
    });

    emit(controller, moveRect(scene, 10));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
    expect(excal.updateScene).toHaveBeenCalledTimes(1);

    emitScene(api, { status: "ok", revision: 2, content: sceneContent(50) });
    expect(excal.updateScene).toHaveBeenCalledTimes(1);
  });

  it("halts auto-save, preserves canvas, and clears active conflict notice on 409 invalid", async () => {
    const { api, controller, scene, excal } = await readyController();
    api.putFile
      .mockResolvedValueOnce({
        kind: "conflict",
        state: { status: "ok", revision: 2, content: sceneContent(50) },
      })
      .mockResolvedValueOnce({
        kind: "conflict",
        state: { status: "invalid", revision: 5, error: "bad scene" },
      });

    emit(controller, moveRect(scene, 10));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
    expect(controller.getSnapshot().conflictNotice).toEqual({
      id: 1,
      revision: 2,
    });
    const updateCallsBefore = excal.updateScene.mock.calls.length;

    const reloaded = sceneFromUpdate(excal.updateScene.mock.calls[0][0]);
    emit(controller, moveRect(reloaded, 20));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);

    expect(excal.updateScene).toHaveBeenCalledTimes(updateCallsBefore);
    expect(controller.getSnapshot()).toMatchObject({
      phase: "invalid",
      revision: 5,
      diskError: "bad scene",
      saveStatus: "idle",
      conflictNotice: null,
    });

    emit(controller, moveRect(reloaded, 30));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS * 3);
    expect(api.putFile).toHaveBeenCalledTimes(2);
  });

  it("delegates to handleInvalidState without showing notice when a 409 ok scene fails restoreScene", async () => {
    const { api, controller, scene, excal } = await readyController();
    api.putFile.mockResolvedValueOnce({
      kind: "conflict",
      state: { status: "ok", revision: 5, content: { elements: "bad" } },
    });

    emit(controller, moveRect(scene, 10));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);

    expect(excal.updateScene).not.toHaveBeenCalled();
    expect(controller.getSnapshot()).toMatchObject({
      phase: "invalid",
      revision: 5,
      saveStatus: "idle",
      conflictNotice: null,
    });

    emit(controller, moveRect(scene, 30));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS * 3);
    expect(api.putFile).toHaveBeenCalledTimes(1);
  });

  it("ignores a stale 409 ok arriving after a newer SSE invalid state", async () => {
    const { api, controller, scene, excal } = await readyController();
    let resolvePut: (result: PutFileResult) => void = () => {};
    api.putFile.mockImplementationOnce(
      () =>
        new Promise<PutFileResult>((resolve) => {
          resolvePut = resolve;
        }),
    );

    emit(controller, moveRect(scene, 10));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);

    emitInvalid(api, { status: "invalid", revision: 4, error: "bad disk" });
    resolvePut({
      kind: "conflict",
      state: { status: "ok", revision: 3, content: sceneContent(50) },
    });
    await vi.advanceTimersByTimeAsync(0);

    expect(excal.updateScene).not.toHaveBeenCalled();
    expect(controller.getSnapshot()).toMatchObject({
      phase: "invalid",
      revision: 4,
      diskError: "bad disk",
      conflictNotice: null,
    });
  });

  it("manages conflictNotice auto-hide, dismiss, consecutive resets, edits, deactivate, and loadInitialData", async () => {
    const { api, controller, scene, excal } = await readyController();
    const currentScene = (): Scene => {
      const lastCall = excal.updateScene.mock.calls.at(-1);
      return lastCall ? sceneFromUpdate(lastCall[0]) : scene;
    };
    const triggerConflict = async (revision: number, x: number) => {
      api.putFile.mockResolvedValueOnce({
        kind: "conflict",
        state: { status: "ok", revision, content: sceneContent(x) },
      });
      emit(controller, moveRect(currentScene(), x + 5));
      await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
    };

    await triggerConflict(2, 20);
    expect(controller.getSnapshot().conflictNotice).toEqual({
      id: 1,
      revision: 2,
    });

    await vi.advanceTimersByTimeAsync(DEFAULT_CONFLICT_NOTICE_MS - 1);
    expect(controller.getSnapshot().conflictNotice).toEqual({
      id: 1,
      revision: 2,
    });
    await vi.advanceTimersByTimeAsync(1);
    expect(controller.getSnapshot().conflictNotice).toBeNull();

    await triggerConflict(3, 30);
    expect(controller.getSnapshot().conflictNotice).toEqual({
      id: 2,
      revision: 3,
    });
    const rev3Scene = currentScene();
    emit(controller, moveRect(rev3Scene, 31));
    expect(controller.getSnapshot().conflictNotice).toEqual({
      id: 2,
      revision: 3,
    });
    emit(controller, rev3Scene);

    await vi.advanceTimersByTimeAsync(3000);
    await triggerConflict(4, 40);
    expect(controller.getSnapshot().conflictNotice).toEqual({
      id: 3,
      revision: 4,
    });

    await vi.advanceTimersByTimeAsync(3000);
    expect(controller.getSnapshot().conflictNotice).toEqual({
      id: 3,
      revision: 4,
    });
    await vi.advanceTimersByTimeAsync(2000);
    expect(controller.getSnapshot().conflictNotice).toBeNull();

    await triggerConflict(5, 50);
    expect(controller.getSnapshot().conflictNotice).toEqual({
      id: 4,
      revision: 5,
    });
    controller.dismissConflictNotice();
    expect(controller.getSnapshot().conflictNotice).toBeNull();

    await triggerConflict(6, 60);
    expect(controller.getSnapshot().conflictNotice).toEqual({
      id: 5,
      revision: 6,
    });
    controller.deactivate();
    expect(controller.getSnapshot().conflictNotice).toBeNull();

    api.getFile.mockResolvedValueOnce({
      kind: "ok",
      revision: 6,
      content: sceneContent(60),
    });
    const reloaded = await loadScene(controller);
    attachAPI(controller, excal);
    emit(controller, reloaded);
    api.putFile.mockResolvedValueOnce({
      kind: "conflict",
      state: { status: "ok", revision: 7, content: sceneContent(70) },
    });
    emit(controller, moveRect(reloaded, 75));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
    expect(controller.getSnapshot().conflictNotice).toEqual({
      id: 6,
      revision: 7,
    });

    api.getFile.mockResolvedValueOnce({
      kind: "ok",
      revision: 7,
      content: sceneContent(70),
    });
    await controller.loadInitialData();
    expect(controller.getSnapshot().conflictNotice).toBeNull();
  });

  it("buffers a 409 ok arriving before attachAPI and applies plus shows notice on attachAPI", async () => {
    const api = fakeApi();
    api.getFile.mockResolvedValue({
      kind: "ok",
      revision: 1,
      content: rawScene,
    });
    api.putFile.mockResolvedValueOnce({
      kind: "conflict",
      state: { status: "ok", revision: 2, content: sceneContent(75) },
    });
    const controller = new SyncController(api);
    const scene = await loadScene(controller);
    emit(controller, scene);

    emit(controller, moveRect(scene, 10));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);

    expect(controller.getSnapshot()).toMatchObject({
      phase: "ready",
      saveStatus: "idle",
      lastError: null,
      conflictNotice: null,
    });

    const excal = fakeExcalidrawAPI();
    attachAPI(controller, excal);

    expect(excal.updateScene).toHaveBeenCalledTimes(1);
    expect(excal.updateScene.mock.calls[0][0].elements[0].x).toBe(75);
    expect(controller.getSnapshot()).toMatchObject({
      phase: "ready",
      revision: 2,
      conflictNotice: { id: 1, revision: 2 },
    });
  });
});

describe("SyncController invalid-disk recovery and forceOverwrite", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  function setLive(
    excal: ReturnType<typeof fakeExcalidrawAPI>,
    scene: Scene,
  ): void {
    excal.getSceneElements.mockReturnValue(scene.elements);
    excal.getAppState.mockReturnValue(scene.appState);
    excal.getFiles.mockReturnValue(scene.files);
  }

  async function loadReady(): Promise<{
    api: ReturnType<typeof fakeApi>;
    controller: SyncController;
    scene: Scene;
    excal: ReturnType<typeof fakeExcalidrawAPI>;
  }> {
    const api = fakeApi();
    api.getFile.mockResolvedValue({
      kind: "ok",
      revision: 1,
      content: rawScene,
    });
    const controller = new SyncController(api);
    const scene = await loadScene(controller);
    const excal = fakeExcalidrawAPI();
    attachAPI(controller, excal);
    emit(controller, scene);
    return { api, controller, scene, excal };
  }

  async function loadInvalidViaSse(revision = 4, error = "bad disk") {
    const ctx = await loadReady();
    emitInvalid(ctx.api, { status: "invalid", revision, error });
    return ctx;
  }

  it("recovers from SSE invalid to a newer valid scene with a conflict notice and no echo PUTs, then saves with the new revision", async () => {
    const { api, controller, scene, excal } = await loadInvalidViaSse();
    excal.updateScene.mockImplementation((update) => {
      emit(controller, sceneFromUpdate(update));
    });

    emit(controller, moveRect(scene, 99));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS * 3);
    expect(api.putFile).not.toHaveBeenCalled();
    expect(controller.getSnapshot().phase).toBe("invalid");

    emitScene(api, { status: "ok", revision: 5, content: remoteWithFile });

    expect(excal.addFiles).toHaveBeenCalledTimes(1);
    expect(excal.addFiles.mock.calls[0][0]).toEqual([
      expect.objectContaining({ id: "f1" }),
    ]);
    expect(excal.updateScene).toHaveBeenCalledTimes(1);
    const update = excal.updateScene.mock.calls[0][0];
    expect(Object.keys(update.appState).sort()).toEqual([
      "gridModeEnabled",
      "gridSize",
      "gridStep",
      "viewBackgroundColor",
    ]);
    expect(update.captureUpdate).toBe(CaptureUpdateAction.NEVER);
    expect(controller.getSnapshot()).toMatchObject({
      phase: "ready",
      revision: 5,
      diskError: null,
      saveStatus: "idle",
      conflictNotice: { id: 1, revision: 5 },
    });

    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS * 3);
    expect(api.putFile).not.toHaveBeenCalled();

    api.putFile.mockResolvedValueOnce({ kind: "ok", revision: 6 });
    emit(controller, setBackground(sceneFromUpdate(update), "#123456"));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
    expect(api.putFile).toHaveBeenCalledTimes(1);
    expect(api.putFile.mock.calls[0][0]).toMatchObject({
      baseRevision: 5,
      force: false,
    });
    expect(controller.getSnapshot()).toMatchObject({
      revision: 6,
      saveStatus: "saved",
    });
  });

  it("clears a pre-invalid pending edit so SSE recovery is not blocked by it", async () => {
    const { api, controller, scene, excal } = await loadReady();
    emit(controller, moveRect(scene, 10));
    emitInvalid(api, { status: "invalid", revision: 2, error: "bad disk" });

    emitScene(api, { status: "ok", revision: 3, content: sceneContent(50) });

    expect(excal.updateScene).toHaveBeenCalledTimes(1);
    expect(excal.updateScene.mock.calls[0][0].elements[0].x).toBe(50);
    expect(controller.getSnapshot()).toMatchObject({
      phase: "ready",
      revision: 3,
      conflictNotice: { id: 1, revision: 3 },
    });
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS * 3);
    expect(api.putFile).not.toHaveBeenCalled();
  });

  it("stays invalid without a notice when the recovery scene fails restoreScene, and force-overwrites with force false", async () => {
    const { api, controller, scene, excal } = await loadInvalidViaSse();

    emitScene(api, {
      status: "ok",
      revision: 5,
      content: { elements: "bad" },
    });

    expect(excal.updateScene).not.toHaveBeenCalled();
    expect(controller.getSnapshot()).toMatchObject({
      phase: "invalid",
      revision: 5,
      conflictNotice: null,
    });
    expect(controller.getSnapshot().diskError).toEqual(expect.any(String));
    expect(controller.getSnapshot().diskError).not.toBe("");

    setLive(excal, moveRect(scene, 10));
    api.putFile.mockResolvedValueOnce({ kind: "ok", revision: 6 });
    controller.forceOverwrite();
    await vi.advanceTimersByTimeAsync(0);

    expect(api.putFile.mock.calls[0][0]).toMatchObject({
      baseRevision: 5,
      force: false,
    });
    expect(controller.getSnapshot()).toMatchObject({
      phase: "ready",
      revision: 6,
      saveStatus: "saved",
    });
  });

  it("buffers an SSE scene arriving while invalid before attachAPI and applies it with a notice on attach", async () => {
    const api = fakeApi();
    api.getFile.mockResolvedValue({
      kind: "ok",
      revision: 1,
      content: rawScene,
    });
    const controller = new SyncController(api);
    await loadScene(controller);

    emitInvalid(api, { status: "invalid", revision: 2, error: "bad disk" });
    emitScene(api, { status: "ok", revision: 3, content: sceneContent(40) });
    expect(controller.getSnapshot()).toMatchObject({
      phase: "invalid",
      revision: 2,
    });

    const excal = fakeExcalidrawAPI();
    attachAPI(controller, excal);

    expect(excal.updateScene).toHaveBeenCalledTimes(1);
    expect(excal.updateScene.mock.calls[0][0].elements[0].x).toBe(40);
    expect(controller.getSnapshot()).toMatchObject({
      phase: "ready",
      revision: 3,
      conflictNotice: { id: 1, revision: 3 },
    });
  });

  it("ignores stale SSE scenes at or below the invalid revision", async () => {
    const { api, controller, excal } = await loadInvalidViaSse();

    emitScene(api, { status: "ok", revision: 4, content: sceneContent(50) });
    emitScene(api, { status: "ok", revision: 3, content: sceneContent(60) });

    expect(excal.updateScene).not.toHaveBeenCalled();
    expect(controller.getSnapshot()).toMatchObject({
      phase: "invalid",
      revision: 4,
      diskError: "bad disk",
      conflictNotice: null,
    });
  });

  it("recovers on reconnect catch-up GET from invalid with a notice and no echo PUTs", async () => {
    const { api, controller, excal } = await loadReady();
    emitInvalid(api, { status: "invalid", revision: 2, error: "bad disk" });
    api.getFile.mockResolvedValueOnce({
      kind: "ok",
      revision: 3,
      content: sceneContent(60),
    });

    emitOpen(api);
    await vi.advanceTimersByTimeAsync(0);

    expect(api.getFile).toHaveBeenCalledTimes(2);
    expect(excal.updateScene).toHaveBeenCalledTimes(1);
    expect(excal.updateScene.mock.calls[0][0].elements[0].x).toBe(60);
    expect(controller.getSnapshot()).toMatchObject({
      phase: "ready",
      revision: 3,
      diskError: null,
      conflictNotice: { id: 1, revision: 3 },
    });
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS * 3);
    expect(api.putFile).not.toHaveBeenCalled();
  });

  it("updates revision and diskError and clears a prior overwrite error on reconnect GET invalid", async () => {
    const { api, controller, scene, excal } = await loadInvalidViaSse(2);
    setLive(excal, moveRect(scene, 10));
    api.putFile.mockResolvedValueOnce({
      kind: "error",
      status: 500,
      message: "boom",
    });
    controller.forceOverwrite();
    await vi.advanceTimersByTimeAsync(0);
    expect(controller.getSnapshot()).toMatchObject({
      saveStatus: "error",
      lastError: "boom",
    });

    api.getFile.mockResolvedValueOnce({
      kind: "invalid",
      revision: 3,
      error: "still bad",
    });
    emitOpen(api);
    await vi.advanceTimersByTimeAsync(0);

    expect(controller.getSnapshot()).toMatchObject({
      phase: "invalid",
      revision: 3,
      diskError: "still bad",
      saveStatus: "idle",
      lastError: null,
    });
  });

  it("forceOverwrite sends force true from the live canvas for server-invalid and resumes sync on 200 OK", async () => {
    const { api, controller, scene, excal } = await loadInvalidViaSse();
    const moved = moveRect(scene, 10);
    setLive(excal, moved);
    api.putFile
      .mockResolvedValueOnce({ kind: "ok", revision: 5 })
      .mockResolvedValueOnce({ kind: "ok", revision: 6 });

    controller.forceOverwrite();
    expect(controller.getSnapshot()).toMatchObject({
      phase: "invalid",
      saveStatus: "saving",
    });
    expect(api.putFile).toHaveBeenCalledTimes(1);
    expect(api.putFile.mock.calls[0][0]).toMatchObject({
      baseRevision: 4,
      force: true,
    });
    expect(
      JSON.parse(api.putFile.mock.calls[0][0].serializedContent).elements[0].x,
    ).toBe(10);

    await vi.advanceTimersByTimeAsync(0);
    expect(controller.getSnapshot()).toMatchObject({
      phase: "ready",
      revision: 5,
      diskError: null,
      lastError: null,
      saveStatus: "saved",
      conflictNotice: null,
    });
    expect(excal.updateScene).not.toHaveBeenCalled();

    emitScene(api, { status: "ok", revision: 5, content: sceneContent(10) });
    expect(excal.updateScene).not.toHaveBeenCalled();
    expect(controller.getSnapshot().conflictNotice).toBeNull();

    emit(controller, moved);
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
    expect(api.putFile).toHaveBeenCalledTimes(1);

    emit(controller, moveRect(moved, 20));
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
    expect(api.putFile).toHaveBeenCalledTimes(2);
    expect(api.putFile.mock.calls[1][0]).toMatchObject({
      baseRevision: 5,
      force: false,
    });
    expect(controller.getSnapshot()).toMatchObject({
      revision: 6,
      saveStatus: "saved",
    });
  });

  it("suppresses its own SSE echo arriving before the force PUT returns 200 OK", async () => {
    const { api, controller, scene, excal } = await loadInvalidViaSse(2);
    setLive(excal, moveRect(scene, 10));
    let resolvePut: (result: PutFileResult) => void = () => {};
    api.putFile.mockImplementationOnce(
      () =>
        new Promise<PutFileResult>((resolve) => {
          resolvePut = resolve;
        }),
    );

    controller.forceOverwrite();
    emitScene(api, { status: "ok", revision: 3, content: sceneContent(10) });
    resolvePut({ kind: "ok", revision: 3 });
    await vi.advanceTimersByTimeAsync(0);

    expect(excal.updateScene).not.toHaveBeenCalled();
    expect(controller.getSnapshot()).toMatchObject({
      phase: "ready",
      revision: 3,
      saveStatus: "saved",
      conflictNotice: null,
    });
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS * 3);
    expect(api.putFile).toHaveBeenCalledTimes(1);
    expect(excal.updateScene).not.toHaveBeenCalled();
  });

  it("does not flip to ready when a 200 OK lands behind a newer SSE invalid", async () => {
    const { api, controller, scene, excal } = await loadInvalidViaSse(2);
    setLive(excal, moveRect(scene, 10));
    let resolvePut: (result: PutFileResult) => void = () => {};
    api.putFile.mockImplementationOnce(
      () =>
        new Promise<PutFileResult>((resolve) => {
          resolvePut = resolve;
        }),
    );

    controller.forceOverwrite();
    emitInvalid(api, {
      status: "invalid",
      revision: 4,
      error: "newer bad",
    });
    resolvePut({ kind: "ok", revision: 3 });
    await vi.advanceTimersByTimeAsync(0);

    expect(excal.updateScene).not.toHaveBeenCalled();
    expect(controller.getSnapshot()).toMatchObject({
      phase: "invalid",
      revision: 4,
      diskError: "newer bad",
      saveStatus: "idle",
      conflictNotice: null,
    });
  });

  it("schedules a follow-up save when the canvas is edited during an in-flight force PUT", async () => {
    const { api, controller, scene, excal } = await loadInvalidViaSse(2);
    setLive(excal, moveRect(scene, 10));
    let resolvePut: (result: PutFileResult) => void = () => {};
    api.putFile
      .mockImplementationOnce(
        () =>
          new Promise<PutFileResult>((resolve) => {
            resolvePut = resolve;
          }),
      )
      .mockResolvedValueOnce({ kind: "ok", revision: 4 });

    controller.forceOverwrite();
    setLive(excal, moveRect(scene, 20));
    resolvePut({ kind: "ok", revision: 3 });
    await vi.advanceTimersByTimeAsync(0);

    expect(controller.getSnapshot()).toMatchObject({
      phase: "ready",
      revision: 3,
      saveStatus: "pending",
    });
    expect(api.putFile).toHaveBeenCalledTimes(1);

    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS);
    expect(api.putFile).toHaveBeenCalledTimes(2);
    expect(api.putFile.mock.calls[1][0]).toMatchObject({
      baseRevision: 3,
      force: false,
    });
    expect(
      JSON.parse(api.putFile.mock.calls[1][0].serializedContent).elements[0].x,
    ).toBe(20);
    expect(controller.getSnapshot()).toMatchObject({
      revision: 4,
      saveStatus: "saved",
    });
  });

  it("forceOverwrite 409 ok applies the freshest buffered scene, shows a notice, and emits no echo PUTs", async () => {
    const { api, controller, scene, excal } = await loadInvalidViaSse(2);
    setLive(excal, moveRect(scene, 10));
    let resolvePut: (result: PutFileResult) => void = () => {};
    api.putFile.mockImplementationOnce(
      () =>
        new Promise<PutFileResult>((resolve) => {
          resolvePut = resolve;
        }),
    );

    controller.forceOverwrite();
    emitScene(api, { status: "ok", revision: 4, content: sceneContent(90) });
    resolvePut({
      kind: "conflict",
      state: { status: "ok", revision: 3, content: sceneContent(50) },
    });
    await vi.advanceTimersByTimeAsync(0);

    expect(excal.updateScene).toHaveBeenCalledTimes(1);
    expect(excal.updateScene.mock.calls[0][0].elements[0].x).toBe(90);
    expect(controller.getSnapshot()).toMatchObject({
      phase: "ready",
      revision: 4,
      saveStatus: "idle",
      conflictNotice: { id: 1, revision: 4 },
    });
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS * 3);
    expect(api.putFile).toHaveBeenCalledTimes(1);
  });

  it("forceOverwrite 409 invalid at a newer revision stays invalid with saveStatus idle", async () => {
    const { api, controller, scene, excal } = await loadInvalidViaSse(2);
    setLive(excal, moveRect(scene, 10));
    api.putFile.mockResolvedValueOnce({
      kind: "conflict",
      state: { status: "invalid", revision: 3, error: "worse" },
    });

    controller.forceOverwrite();
    await vi.advanceTimersByTimeAsync(0);

    expect(excal.updateScene).not.toHaveBeenCalled();
    expect(controller.getSnapshot()).toMatchObject({
      phase: "invalid",
      revision: 3,
      diskError: "worse",
      saveStatus: "idle",
    });
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS * 3);
    expect(api.putFile).toHaveBeenCalledTimes(1);
  });

  it("forceOverwrite same-revision 409 resets saving to idle so a retry can succeed", async () => {
    const { api, controller, scene, excal } = await loadInvalidViaSse(2);
    setLive(excal, moveRect(scene, 10));
    api.putFile
      .mockResolvedValueOnce({
        kind: "conflict",
        state: { status: "invalid", revision: 2, error: "same" },
      })
      .mockResolvedValueOnce({ kind: "ok", revision: 3 });

    controller.forceOverwrite();
    await vi.advanceTimersByTimeAsync(0);
    expect(controller.getSnapshot()).toMatchObject({
      phase: "invalid",
      revision: 2,
      saveStatus: "idle",
    });

    controller.forceOverwrite();
    await vi.advanceTimersByTimeAsync(0);
    expect(api.putFile).toHaveBeenCalledTimes(2);
    expect(api.putFile.mock.calls[1][0]).toMatchObject({
      baseRevision: 2,
      force: true,
    });
    expect(controller.getSnapshot()).toMatchObject({
      phase: "ready",
      revision: 3,
      saveStatus: "saved",
    });
  });

  it("forceOverwrite network error stays invalid with retryable error feedback, then a retry succeeds", async () => {
    const { api, controller, scene, excal } = await loadInvalidViaSse(2);
    setLive(excal, moveRect(scene, 10));
    api.putFile
      .mockResolvedValueOnce({
        kind: "error",
        status: 500,
        message: "write failed",
      })
      .mockResolvedValueOnce({ kind: "ok", revision: 3 });

    controller.forceOverwrite();
    await vi.advanceTimersByTimeAsync(0);
    expect(controller.getSnapshot()).toMatchObject({
      phase: "invalid",
      revision: 2,
      diskError: "bad disk",
      saveStatus: "error",
      lastError: "write failed",
    });

    controller.forceOverwrite();
    await vi.advanceTimersByTimeAsync(0);
    expect(api.putFile).toHaveBeenCalledTimes(2);
    expect(controller.getSnapshot()).toMatchObject({
      phase: "ready",
      revision: 3,
      saveStatus: "saved",
      lastError: null,
    });
  });

  it("forceOverwrite error flushes a valid scene buffered during the PUT", async () => {
    const { api, controller, scene, excal } = await loadInvalidViaSse(2);
    setLive(excal, moveRect(scene, 10));
    let resolvePut: (result: PutFileResult) => void = () => {};
    api.putFile.mockImplementationOnce(
      () =>
        new Promise<PutFileResult>((resolve) => {
          resolvePut = resolve;
        }),
    );

    controller.forceOverwrite();
    emitScene(api, { status: "ok", revision: 3, content: sceneContent(70) });
    resolvePut({ kind: "error", status: 500, message: "boom" });
    await vi.advanceTimersByTimeAsync(0);

    expect(excal.updateScene).toHaveBeenCalledTimes(1);
    expect(excal.updateScene.mock.calls[0][0].elements[0].x).toBe(70);
    expect(controller.getSnapshot()).toMatchObject({
      phase: "ready",
      revision: 3,
      saveStatus: "idle",
      lastError: null,
      conflictNotice: { id: 1, revision: 3 },
    });
    await vi.advanceTimersByTimeAsync(DEFAULT_SAVE_DEBOUNCE_MS * 3);
    expect(api.putFile).toHaveBeenCalledTimes(1);
  });

  it("forceOverwrite is a no-op while ready", async () => {
    const { api, controller, scene, excal } = await loadReady();
    setLive(excal, moveRect(scene, 99));
    api.putFile.mockResolvedValue({ kind: "ok", revision: 2 });

    controller.forceOverwrite();

    expect(api.putFile).not.toHaveBeenCalled();
    expect(controller.getSnapshot()).toMatchObject({
      phase: "ready",
      revision: 1,
      saveStatus: "idle",
    });
  });

  it("forceOverwrite is a no-op while a PUT is already in flight", async () => {
    const { api, controller, scene, excal } = await loadInvalidViaSse(2);
    setLive(excal, moveRect(scene, 10));
    let resolvePut: (result: PutFileResult) => void = () => {};
    api.putFile.mockImplementationOnce(
      () =>
        new Promise<PutFileResult>((resolve) => {
          resolvePut = resolve;
        }),
    );

    controller.forceOverwrite();
    controller.forceOverwrite();
    expect(api.putFile).toHaveBeenCalledTimes(1);

    resolvePut({ kind: "ok", revision: 3 });
    await vi.advanceTimersByTimeAsync(0);
    expect(controller.getSnapshot()).toMatchObject({
      phase: "ready",
      revision: 3,
      saveStatus: "saved",
    });
  });

  it("forceOverwrite is a no-op without an attached API", async () => {
    const api = fakeApi();
    api.getFile.mockResolvedValue({
      kind: "invalid",
      revision: 1,
      error: "bad json",
    });
    api.putFile.mockResolvedValue({ kind: "ok", revision: 2 });
    const controller = new SyncController(api);
    await controller.loadInitialData();

    controller.forceOverwrite();

    expect(api.putFile).not.toHaveBeenCalled();
    expect(controller.getSnapshot()).toMatchObject({
      phase: "invalid",
      revision: 1,
    });
  });

  it("preserves testDebounceMs from an initially invalid GET through force-overwrite recovery", async () => {
    const donor = await loadReady();
    const moved = moveRect(donor.scene, 10);

    const api = fakeApi();
    api.getFile.mockResolvedValue({
      kind: "invalid",
      revision: 1,
      error: "bad json",
      testDebounceMs: 40,
    });
    api.putFile
      .mockResolvedValueOnce({ kind: "ok", revision: 2 })
      .mockResolvedValueOnce({ kind: "ok", revision: 3 });
    const controller = new SyncController(api);
    const restored = await controller.loadInitialData();
    expect(restored).toBeNull();
    expect(controller.getSnapshot()).toMatchObject({
      phase: "invalid",
      revision: 1,
      diskError: "bad json",
    });

    const excal = fakeExcalidrawAPI();
    attachAPI(controller, excal);
    setLive(excal, moved);
    controller.forceOverwrite();
    await vi.advanceTimersByTimeAsync(0);
    expect(controller.getSnapshot()).toMatchObject({
      phase: "ready",
      revision: 2,
      saveStatus: "saved",
    });

    emit(controller, moveRect(moved, 20));
    await vi.advanceTimersByTimeAsync(39);
    expect(api.putFile).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(api.putFile).toHaveBeenCalledTimes(2);
    expect(api.putFile.mock.calls[1][0]).toMatchObject({
      baseRevision: 2,
      force: false,
    });
  });
});

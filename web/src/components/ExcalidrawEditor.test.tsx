import { restore } from "@excalidraw/excalidraw";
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
  ExcalidrawImperativeAPI,
  ExcalidrawProps,
} from "@excalidraw/excalidraw/types";
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { StrictMode } from "react";
import type { Mock } from "vitest";
import { afterEach, describe, expect, it, vi } from "vitest";
import { CONFLICT_NOTICE_EXIT_MS } from "@/components/ConflictNotice";
import { ExcalidrawEditor } from "@/components/ExcalidrawEditor";
import type { RenderNotificationHandler } from "@/events/stream";
import type { ExportedImage } from "@/render/export";
import { exportScene as exportSceneImpl } from "@/render/export";
import { DEFAULT_SELECTION_DEBOUNCE_MS } from "@/selection/reporter";
import {
  DEFAULT_CONFLICT_NOTICE_MS,
  DEFAULT_SAVED_SETTLE_MS,
} from "@/sync/controller";
import { FakeEventSource } from "@/test/fakeEventSource";

vi.mock("@/render/export", () => ({ exportScene: vi.fn() }));

const exportScene = vi.mocked(exportSceneImpl);

function deferredImage() {
  let resolve: (image: ExportedImage) => void = () => {};
  const promise = new Promise<ExportedImage>((res) => {
    resolve = res;
  });
  return { promise, resolve };
}

type FakeExcalidrawAPI = {
  readonly updateScene: Mock;
  readonly addFiles: Mock;
  readonly getFiles: Mock;
  readonly getAppState: Mock;
  readonly getSceneElements: () => readonly OrderedExcalidrawElement[];
  readonly setSyncedScene: (
    elements: readonly OrderedExcalidrawElement[],
    appState: AppState,
    files: BinaryFiles,
  ) => void;
};

const captured = vi.hoisted(() => ({
  props: null as ExcalidrawProps | null,
  api: null as FakeExcalidrawAPI | null,
  renders: 0,
}));

vi.mock("@excalidraw/excalidraw", async (importOriginal) => {
  const actual =
    await importOriginal<typeof import("@excalidraw/excalidraw")>();
  const React = await import("react");
  return {
    ...actual,
    Excalidraw: (props: ExcalidrawProps) => {
      captured.props = props;
      captured.renders += 1;
      const apiRef = React.useRef<FakeExcalidrawAPI | null>(null);
      if (apiRef.current === null) {
        apiRef.current = createFakeExcalidrawAPI();
      }
      captured.api = apiRef.current;
      React.useEffect(() => {
        props.excalidrawAPI?.(
          apiRef.current as unknown as ExcalidrawImperativeAPI,
        );
      }, [props.excalidrawAPI]);
      return React.createElement(
        "div",
        { "data-testid": "excalidraw-canvas" },
        props.renderTopRightUI?.(false, {} as never),
        props.children,
      );
    },
  };
});

function createFakeExcalidrawAPI(): FakeExcalidrawAPI {
  let elements: readonly OrderedExcalidrawElement[] = [];
  let appState: Partial<AppState> = {};
  let files: BinaryFiles = {};
  return {
    updateScene: vi.fn(
      (update: {
        elements?: readonly OrderedExcalidrawElement[];
        appState?: Partial<AppState>;
      }) => {
        elements = update.elements ?? elements;
        appState = { ...appState, ...update.appState };
        // Excalidraw reports scene updates through an async onChange.
        setTimeout(() => {
          captured.props?.onChange?.(elements, appState as AppState, files);
        }, 0);
      },
    ),
    addFiles: vi.fn((next: BinaryFileData[]) => {
      for (const file of next) {
        files = { ...files, [file.id]: file };
      }
    }),
    getFiles: vi.fn(() => files),
    getAppState: vi.fn(() => appState as AppState),
    getSceneElements: () => elements,
    setSyncedScene: (nextElements, nextAppState, nextFiles) => {
      elements = nextElements;
      appState = { ...nextAppState };
      files = nextFiles;
    },
  };
}

type PutBody = {
  baseRevision: number;
  force: boolean;
  content: {
    elements: { id: string; x: number }[];
    appState: Record<string, unknown>;
    files: Record<string, unknown>;
  };
};

const rawScene = {
  elements: [
    { id: "r1", type: "rectangle", x: 0, y: 0, width: 100, height: 50 },
  ],
  appState: { viewBackgroundColor: "#ffffff" },
  files: {},
};

const remoteScene = {
  elements: [
    { id: "r1", type: "rectangle", x: 90, y: 0, width: 100, height: 50 },
  ],
  appState: { viewBackgroundColor: "#ffffff" },
  files: {},
};

const renderTargetScene = {
  elements: [
    { id: "r1", type: "rectangle", x: 500, y: 0, width: 100, height: 50 },
  ],
  appState: { viewBackgroundColor: "#ffffff" },
  files: {},
};

const renderInputBody = {
  scene: renderTargetScene,
  options: { format: "png", scale: 1, background: "scene" },
};

function stubFetch(): Mock<typeof fetch> {
  const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
    if (input === "/api/render/req-1/input") {
      return new Response(JSON.stringify(renderInputBody), { status: 200 });
    }
    if (input === "/api/render/req-1/result" && init?.method === "POST") {
      return new Response(null, { status: 204 });
    }
    if (input === "/api/selection" && init?.method === "POST") {
      return new Response(null, { status: 204 });
    }
    if (init?.method === "PUT") {
      return new Response(JSON.stringify({ status: "ok", revision: 2 }), {
        status: 200,
      });
    }
    return new Response(
      JSON.stringify({
        status: "ok",
        revision: 1,
        content: rawScene,
        testDebounceMs: 20,
      }),
      { status: 200 },
    );
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

function putBodies(fetchMock: Mock<typeof fetch>): PutBody[] {
  return fetchMock.mock.calls
    .filter(([, init]) => init?.method === "PUT")
    .map(([, init]) => JSON.parse(String(init?.body)) as PutBody);
}

function selectionPosts(fetchMock: Mock<typeof fetch>) {
  return fetchMock.mock.calls
    .filter(
      ([input, init]) => input === "/api/selection" && init?.method === "POST",
    )
    .map(
      ([, init]) => JSON.parse(String(init?.body)) as Record<string, unknown>,
    );
}

function getCalls(fetchMock: Mock<typeof fetch>): number {
  return fetchMock.mock.calls.filter(
    ([input, init]) =>
      input === "/api/file" && (init?.method ?? "GET") === "GET",
  ).length;
}

function renderPosts(fetchMock: Mock<typeof fetch>) {
  return fetchMock.mock.calls.filter(
    ([input, init]) =>
      input === "/api/render/req-1/result" && init?.method === "POST",
  );
}

function mountEditor(strict = false, onRender?: RenderNotificationHandler) {
  const fetchMock = stubFetch();
  FakeEventSource.reset();
  vi.stubGlobal("EventSource", FakeEventSource);
  const view = render(
    strict ? (
      <StrictMode>
        <ExcalidrawEditor onRender={onRender} />
      </StrictMode>
    ) : (
      <ExcalidrawEditor onRender={onRender} />
    ),
  );
  return { fetchMock, ...view };
}

async function loadInitialData(): Promise<RestoredDataState> {
  const initialData = captured.props?.initialData as
    | (() => Promise<RestoredDataState | null>)
    | undefined;
  if (!initialData) {
    throw new Error("Excalidraw initialData was not provided");
  }
  const scene = await act(() => initialData());
  if (!scene) {
    throw new Error("expected a loaded scene");
  }
  return scene;
}

function excalidrawApi(): FakeExcalidrawAPI {
  if (!captured.api) {
    throw new Error("Excalidraw excalidrawAPI was not provided");
  }
  return captured.api;
}

function source(): FakeEventSource {
  const current = FakeEventSource.instances.at(-1);
  if (!current) {
    throw new Error("expected an SSE source");
  }
  return current;
}

function emitSse(content: Record<string, unknown>, revision: number): void {
  act(() => source().emitScene({ status: "ok", revision, content }));
}

function emitSseInvalid(revision: number, error: string): void {
  act(() => source().emitInvalid({ status: "invalid", revision, error }));
}

function movedElements(
  elements: readonly OrderedExcalidrawElement[],
  x: number,
): OrderedExcalidrawElement[] {
  return elements.map((el) =>
    el.id === "r1"
      ? {
          ...el,
          x,
          version: el.version + 1,
          versionNonce: el.versionNonce + 1,
        }
      : el,
  ) as OrderedExcalidrawElement[];
}

function emitSseOpen(): void {
  act(() => source().emitOpen());
}

function emitSseError(closed: boolean): void {
  act(() => source().emitError(closed));
}

function emitChange(
  elements: readonly OrderedExcalidrawElement[],
  appState: AppState,
  files: BinaryFiles,
): void {
  captured.api?.setSyncedScene(elements, appState, files);
  act(() => {
    captured.props?.onChange?.(elements, appState, files);
  });
}

function wait(ms: number): Promise<void> {
  return act(() => new Promise<void>((resolve) => setTimeout(resolve, ms)));
}

function badge(): HTMLElement {
  return screen.getByTestId("sync-status-badge");
}

describe("ExcalidrawEditor sync wiring", () => {
  afterEach(() => {
    exportScene.mockReset();
    vi.unstubAllGlobals();
    vi.useRealTimers();
    captured.props = null;
    captured.api = null;
    captured.renders = 0;
  });

  it("makes no PUT for mount, initial onChange, or scroll, zoom, and selection", async () => {
    const { fetchMock } = mountEditor();
    const scene = await loadInitialData();
    const appState = scene.appState as AppState;

    emitChange(scene.elements, appState, scene.files);
    emitChange(
      scene.elements,
      {
        ...appState,
        scrollX: 120,
        scrollY: -40,
        zoom: { value: 2 } as AppState["zoom"],
        selectedElementIds: { r1: true },
      },
      scene.files,
    );
    await wait(80);

    expect(putBodies(fetchMock)).toHaveLength(0);
  });

  it("saves real element, background, grid, and file edits in one debounced PUT without ephemeral keys", async () => {
    const { fetchMock } = mountEditor();
    const scene = await loadInitialData();
    const appState = scene.appState as AppState;
    emitChange(scene.elements, appState, scene.files);

    const [imageElement] = restoreImage();
    const files: BinaryFiles = {
      f1: {
        id: "f1" as FileId,
        mimeType: "image/png",
        dataURL: "data:image/png;base64,AAAA" as DataURL,
        created: 1,
        lastRetrieved: 1,
      },
    };
    const moved = scene.elements.map((el) =>
      el.id === "r1"
        ? {
            ...el,
            x: 40,
            version: el.version + 1,
            versionNonce: el.versionNonce + 1,
          }
        : el,
    ) as OrderedExcalidrawElement[];
    emitChange(
      [...moved, imageElement],
      {
        ...appState,
        viewBackgroundColor: "#000000",
        gridSize: 20,
        gridModeEnabled: true,
      },
      files,
    );

    await waitFor(() => expect(putBodies(fetchMock)).toHaveLength(1));
    const [body] = putBodies(fetchMock);
    expect(body.baseRevision).toBe(1);
    expect(body.content.appState).toMatchObject({
      viewBackgroundColor: "#000000",
      gridSize: 20,
      gridModeEnabled: true,
    });
    expect(body.content.appState).not.toHaveProperty("scrollX");
    expect(body.content.appState).not.toHaveProperty("zoom");
    expect(body.content.appState).not.toHaveProperty("selectedElementIds");
    expect(body.content.files).toHaveProperty("f1");
    expect(body.content.elements.find((el) => el.id === "r1")?.x).toBe(40);
  });

  it("loads and saves cleanly when mounted under StrictMode", async () => {
    const { fetchMock } = mountEditor(true);
    const scene = await loadInitialData();
    const appState = scene.appState as AppState;
    emitChange(scene.elements, appState, scene.files);
    emitChange(
      scene.elements,
      { ...appState, viewBackgroundColor: "#000000" },
      scene.files,
    );

    await waitFor(() => expect(putBodies(fetchMock)).toHaveLength(1));
  });

  it("fires no PUT when unmounted with a debounce pending", async () => {
    const { fetchMock, unmount } = mountEditor();
    const scene = await loadInitialData();
    const appState = scene.appState as AppState;
    emitChange(scene.elements, appState, scene.files);
    emitChange(
      scene.elements,
      { ...appState, viewBackgroundColor: "#000000" },
      scene.files,
    );

    unmount();
    await wait(80);

    expect(putBodies(fetchMock)).toHaveLength(0);
  });

  it("applies a live SSE scene to the canvas with no write-back PUTs", async () => {
    const { fetchMock } = mountEditor();
    await loadInitialData();
    const rendersBefore = captured.renders;

    emitSse(remoteScene, 2);
    await wait(80);

    expect(excalidrawApi().updateScene).toHaveBeenCalledTimes(1);
    expect(excalidrawApi().getSceneElements()[0].x).toBe(90);
    expect(putBodies(fetchMock)).toHaveLength(0);
    expect(captured.renders).toBe(rendersBefore);
  });

  it("shows Reconnecting and resyncs on reconnect", async () => {
    const { fetchMock } = mountEditor();
    await loadInitialData();
    emitSseOpen();
    await wait(0);
    expect(badge()).toHaveAttribute("data-status", "connected");

    emitSseError(false);
    expect(badge()).toHaveAttribute("data-status", "reconnecting");

    const before = getCalls(fetchMock);
    emitSseOpen();
    expect(badge()).toHaveAttribute("data-status", "connected");
    expect(getCalls(fetchMock)).toBe(before + 1);
  });

  it("shows Saving, Saved, then Connected for a local edit without re-rendering Excalidraw", async () => {
    vi.useFakeTimers();
    const { fetchMock } = mountEditor();
    const scene = await loadInitialData();
    const appState = scene.appState as AppState;
    emitSseOpen();
    const rendersBefore = captured.renders;

    emitChange(scene.elements, appState, scene.files);
    emitChange(
      scene.elements.map((el) =>
        el.id === "r1"
          ? {
              ...el,
              x: 40,
              version: el.version + 1,
              versionNonce: el.versionNonce + 1,
            }
          : el,
      ) as OrderedExcalidrawElement[],
      appState,
      scene.files,
    );
    expect(badge()).toHaveAttribute("data-status", "saving");

    await act(async () => {
      await vi.advanceTimersByTimeAsync(20);
    });
    expect(badge()).toHaveAttribute("data-status", "saved");
    expect(putBodies(fetchMock)).toHaveLength(1);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(DEFAULT_SAVED_SETTLE_MS);
    });
    expect(badge()).toHaveAttribute("data-status", "connected");
    expect(captured.renders).toBe(rendersBefore);
  });

  it("shares one live SSE stream across repeat loads and a StrictMode remount, and closes it on unmount", async () => {
    const { unmount } = mountEditor(true);
    await loadInitialData();
    await loadInitialData();

    expect(FakeEventSource.instances).toHaveLength(1);
    expect(FakeEventSource.instances[0].readyState).not.toBe(2);

    unmount();
    expect(
      FakeEventSource.instances.every(
        (candidate) => candidate.readyState === 2,
      ),
    ).toBe(true);
  });

  it("exports the pinned scene B while the editor holds unsaved edit C, without touching the editor, selection or saves", async () => {
    vi.useFakeTimers();
    const exportGate = deferredImage();
    exportScene.mockReturnValue(exportGate.promise);
    const { fetchMock } = mountEditor();
    const scene = await loadInitialData();
    const appState = scene.appState as AppState;
    emitSseOpen();
    emitChange(scene.elements, appState, scene.files);
    emitChange(movedElements(scene.elements, 40), appState, scene.files);
    const rendersBefore = captured.renders;
    expect(selectionPosts(fetchMock)).toHaveLength(0);

    act(() => source().emitRender({ requestId: "req-1" }));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(exportScene).toHaveBeenCalledTimes(1);
    const exported = exportScene.mock.calls[0][0] as unknown as {
      scene: { elements: { x: number }[] };
    };
    expect(exported.scene.elements[0].x).toBe(500);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(20);
    });
    expect(putBodies(fetchMock)).toHaveLength(1);
    expect(putBodies(fetchMock)[0].content.elements[0].x).toBe(40);
    expect(renderPosts(fetchMock)).toHaveLength(0);

    exportGate.resolve({
      blob: new Blob(["png"], { type: "image/png" }),
      width: 800,
      height: 600,
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(DEFAULT_SELECTION_DEBOUNCE_MS);
    });

    expect(renderPosts(fetchMock)).toHaveLength(1);
    expect(putBodies(fetchMock)).toHaveLength(1);
    expect(excalidrawApi().updateScene).not.toHaveBeenCalled();
    expect(excalidrawApi().getSceneElements()[0].x).toBe(40);
    // Only the report caused by the user's own edit; the export adds none.
    expect(selectionPosts(fetchMock)).toHaveLength(1);
    expect(captured.renders).toBe(rendersBefore);
  });

  it("drops the render result when the editor unmounts during export", async () => {
    vi.useFakeTimers();
    const exportGate = deferredImage();
    exportScene.mockReturnValue(exportGate.promise);
    const { fetchMock, unmount } = mountEditor();
    await loadInitialData();

    act(() => source().emitRender({ requestId: "req-1" }));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(exportScene).toHaveBeenCalledTimes(1);

    unmount();
    exportGate.resolve({
      blob: new Blob(["png"], { type: "image/png" }),
      width: 1,
      height: 1,
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(50);
    });
    expect(renderPosts(fetchMock)).toHaveLength(0);
  });

  it("reflects the open stream to a repeat load and delivers each scene event once", async () => {
    const { fetchMock } = mountEditor();
    await loadInitialData();
    emitSseOpen();
    await wait(0);
    expect(badge()).toHaveAttribute("data-status", "connected");

    await loadInitialData();
    await wait(0);
    expect(badge()).toHaveAttribute("data-status", "connected");
    expect(FakeEventSource.instances).toHaveLength(1);

    emitSse(remoteScene, 2);
    await wait(80);
    expect(excalidrawApi().updateScene).toHaveBeenCalledTimes(1);
    expect(putBodies(fetchMock)).toHaveLength(0);
  });

  it("catches up from disk when the shared stream reconnects after a repeat load", async () => {
    const { fetchMock } = mountEditor();
    await loadInitialData();
    await loadInitialData();
    emitSseOpen();
    await wait(0);

    emitSseError(false);
    expect(badge()).toHaveAttribute("data-status", "reconnecting");
    const before = getCalls(fetchMock);
    emitSseOpen();
    expect(badge()).toHaveAttribute("data-status", "connected");
    expect(getCalls(fetchMock)).toBe(before + 1);
  });

  it("forwards render notifications to the injected handler and aborts them on unmount", async () => {
    const onRender = vi.fn<RenderNotificationHandler>();
    const { fetchMock, unmount } = mountEditor(false, onRender);
    await loadInitialData();
    const rendersBefore = captured.renders;

    act(() => source().emitRender({ requestId: "req-1" }));
    act(() => source().emitRawRender("not json"));
    act(() => source().emitRender({ requestId: 5 }));
    await wait(80);

    expect(onRender).toHaveBeenCalledTimes(1);
    expect(onRender.mock.calls[0][0]).toBe("req-1");
    expect(putBodies(fetchMock)).toHaveLength(0);
    expect(captured.renders).toBe(rendersBefore);

    const signal = onRender.mock.calls[0][1];
    unmount();
    expect(signal.aborted).toBe(true);
  });

  it("reloads the canvas on a 409 ok conflict, dismisses the notice, avoids Excalidraw re-renders, and saves next edit with baseRevision 2", async () => {
    vi.useFakeTimers();
    const { fetchMock } = mountEditor();
    let putCount = 0;
    fetchMock.mockImplementation(async (_input, init) => {
      if (init?.method === "PUT") {
        putCount += 1;
        if (putCount === 1) {
          return new Response(
            JSON.stringify({
              status: "ok",
              revision: 2,
              content: remoteScene,
            }),
            { status: 409 },
          );
        }
        return new Response(JSON.stringify({ status: "ok", revision: 3 }), {
          status: 200,
        });
      }
      return new Response(
        JSON.stringify({
          status: "ok",
          revision: 1,
          content: rawScene,
          testDebounceMs: 20,
        }),
        { status: 200 },
      );
    });

    const scene = await loadInitialData();
    const appState = scene.appState as AppState;
    emitSseOpen();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    const rendersBefore = captured.renders;

    emitChange(scene.elements, appState, scene.files);
    emitChange(
      scene.elements.map((el) =>
        el.id === "r1"
          ? {
              ...el,
              x: 40,
              version: el.version + 1,
              versionNonce: el.versionNonce + 1,
            }
          : el,
      ) as OrderedExcalidrawElement[],
      appState,
      scene.files,
    );

    await act(async () => {
      await vi.advanceTimersByTimeAsync(20);
      await vi.advanceTimersByTimeAsync(0);
      await vi.advanceTimersByTimeAsync(100);
    });

    expect(putBodies(fetchMock)).toHaveLength(1);
    expect(excalidrawApi().updateScene).toHaveBeenCalledTimes(1);
    expect(excalidrawApi().getSceneElements()[0].x).toBe(90);
    expect(badge()).toHaveAttribute("data-status", "connected");
    const notice = screen.getByTestId("conflict-notice");
    expect(notice).toHaveAttribute("data-revision", "2");
    expect(captured.renders).toBe(rendersBefore);

    fireEvent.click(screen.getByTestId("conflict-notice-dismiss"));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(CONFLICT_NOTICE_EXIT_MS);
    });
    expect(screen.queryByTestId("conflict-notice")).not.toBeInTheDocument();
    expect(captured.renders).toBe(rendersBefore);

    const reloadedElements = excalidrawApi().getSceneElements();
    emitChange(
      reloadedElements.map((el) =>
        el.id === "r1"
          ? {
              ...el,
              x: 120,
              version: el.version + 1,
              versionNonce: el.versionNonce + 1,
            }
          : el,
      ) as OrderedExcalidrawElement[],
      appState,
      scene.files,
    );

    await act(async () => {
      await vi.advanceTimersByTimeAsync(20);
    });

    expect(putBodies(fetchMock)).toHaveLength(2);
    expect(putBodies(fetchMock)[1].baseRevision).toBe(2);
    expect(captured.renders).toBe(rendersBefore);
  });

  it("auto-hides the conflict notice after DEFAULT_CONFLICT_NOTICE_MS", async () => {
    vi.useFakeTimers();
    const { fetchMock } = mountEditor();
    fetchMock.mockImplementation(async (_input, init) => {
      if (init?.method === "PUT") {
        return new Response(
          JSON.stringify({
            status: "ok",
            revision: 2,
            content: remoteScene,
          }),
          { status: 409 },
        );
      }
      return new Response(
        JSON.stringify({
          status: "ok",
          revision: 1,
          content: rawScene,
          testDebounceMs: 20,
        }),
        { status: 200 },
      );
    });

    const scene = await loadInitialData();
    const appState = scene.appState as AppState;
    emitSseOpen();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    const rendersBefore = captured.renders;

    emitChange(scene.elements, appState, scene.files);
    emitChange(
      scene.elements.map((el) =>
        el.id === "r1"
          ? {
              ...el,
              x: 40,
              version: el.version + 1,
              versionNonce: el.versionNonce + 1,
            }
          : el,
      ) as OrderedExcalidrawElement[],
      appState,
      scene.files,
    );

    await act(async () => {
      await vi.advanceTimersByTimeAsync(20);
      await vi.advanceTimersByTimeAsync(0);
    });

    expect(screen.getByTestId("conflict-notice")).toHaveAttribute(
      "data-revision",
      "2",
    );

    await act(async () => {
      await vi.advanceTimersByTimeAsync(DEFAULT_CONFLICT_NOTICE_MS - 1);
    });
    expect(screen.getByTestId("conflict-notice")).toBeInTheDocument();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(1 + CONFLICT_NOTICE_EXIT_MS);
    });
    expect(screen.queryByTestId("conflict-notice")).not.toBeInTheDocument();
    expect(captured.renders).toBe(rendersBefore);
  });

  it("preserves the canvas and pauses sync without a conflict notice on a 409 invalid conflict", async () => {
    vi.useFakeTimers();
    const { fetchMock } = mountEditor();
    fetchMock.mockImplementation(async (_input, init) => {
      if (init?.method === "PUT") {
        return new Response(
          JSON.stringify({
            status: "invalid",
            revision: 2,
            error: "bad json on disk",
          }),
          { status: 409 },
        );
      }
      return new Response(
        JSON.stringify({
          status: "ok",
          revision: 1,
          content: rawScene,
          testDebounceMs: 20,
        }),
        { status: 200 },
      );
    });

    const scene = await loadInitialData();
    const appState = scene.appState as AppState;
    emitSseOpen();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });

    emitChange(scene.elements, appState, scene.files);
    emitChange(
      scene.elements.map((el) =>
        el.id === "r1"
          ? {
              ...el,
              x: 40,
              version: el.version + 1,
              versionNonce: el.versionNonce + 1,
            }
          : el,
      ) as OrderedExcalidrawElement[],
      appState,
      scene.files,
    );

    await act(async () => {
      await vi.advanceTimersByTimeAsync(20);
      await vi.advanceTimersByTimeAsync(100);
    });

    expect(excalidrawApi().updateScene).not.toHaveBeenCalled();
    expect(badge()).toHaveAttribute("data-status", "paused");
    expect(screen.queryByTestId("conflict-notice")).not.toBeInTheDocument();
    expect(putBodies(fetchMock)).toHaveLength(1);
  });

  it("shows the invalid banner, blocks auto-saves, then recovers on a valid SSE scene with no echo PUTs or Excalidraw re-renders", async () => {
    const { fetchMock } = mountEditor();
    const scene = await loadInitialData();
    const appState = scene.appState as AppState;
    emitSseOpen();
    await wait(0);
    const rendersBefore = captured.renders;

    emitSseInvalid(2, "bad json");
    expect(screen.getByTestId("invalid-disk-banner")).toHaveAttribute(
      "data-revision",
      "2",
    );
    expect(badge()).toHaveAttribute("data-status", "paused");

    emitChange(movedElements(scene.elements, 40), appState, scene.files);
    await wait(80);
    expect(putBodies(fetchMock)).toHaveLength(0);
    expect(screen.getByTestId("invalid-disk-banner")).toBeInTheDocument();

    emitSse(remoteScene, 3);
    expect(screen.queryByTestId("invalid-disk-banner")).not.toBeInTheDocument();
    expect(excalidrawApi().getSceneElements()[0].x).toBe(90);
    expect(screen.getByTestId("conflict-notice")).toHaveAttribute(
      "data-revision",
      "3",
    );
    expect(badge()).toHaveAttribute("data-status", "connected");

    await wait(80);
    expect(putBodies(fetchMock)).toHaveLength(0);
    expect(captured.renders).toBe(rendersBefore);
  });

  it("two-step force-overwrite hides the banner immediately, saves with force true, and resumes sync without a conflict notice or Excalidraw re-renders", async () => {
    vi.useFakeTimers();
    const { fetchMock } = mountEditor();
    let putCount = 0;
    fetchMock.mockImplementation(async (_input, init) => {
      if (init?.method === "PUT") {
        putCount += 1;
        return new Response(
          JSON.stringify({ status: "ok", revision: putCount === 1 ? 3 : 4 }),
          { status: 200 },
        );
      }
      return new Response(
        JSON.stringify({
          status: "ok",
          revision: 1,
          content: rawScene,
          testDebounceMs: 20,
        }),
        { status: 200 },
      );
    });

    const scene = await loadInitialData();
    const appState = scene.appState as AppState;
    emitSseOpen();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    const rendersBefore = captured.renders;

    emitSseInvalid(2, "bad json");
    emitChange(movedElements(scene.elements, 40), appState, scene.files);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(100);
    });
    expect(putBodies(fetchMock)).toHaveLength(0);
    expect(badge()).toHaveAttribute("data-status", "paused");

    fireEvent.click(screen.getByTestId("invalid-disk-overwrite"));
    expect(putBodies(fetchMock)).toHaveLength(0);
    expect(screen.getByTestId("invalid-disk-banner")).toBeInTheDocument();

    fireEvent.click(screen.getByTestId("invalid-disk-confirm"));
    expect(screen.queryByTestId("invalid-disk-banner")).not.toBeInTheDocument();
    expect(badge()).toHaveAttribute("data-status", "saving");

    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(badge()).toHaveAttribute("data-status", "saved");
    expect(putBodies(fetchMock)).toHaveLength(1);
    expect(putBodies(fetchMock)[0]).toMatchObject({
      baseRevision: 2,
      force: true,
    });
    expect(putBodies(fetchMock)[0].content.elements[0].x).toBe(40);
    expect(screen.queryByTestId("conflict-notice")).not.toBeInTheDocument();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(DEFAULT_SAVED_SETTLE_MS);
    });
    expect(badge()).toHaveAttribute("data-status", "connected");

    emitChange(
      movedElements(excalidrawApi().getSceneElements(), 120),
      appState,
      scene.files,
    );
    await act(async () => {
      await vi.advanceTimersByTimeAsync(20);
    });
    expect(putBodies(fetchMock)).toHaveLength(2);
    expect(putBodies(fetchMock)[1]).toMatchObject({
      baseRevision: 3,
      force: false,
    });
    expect(captured.renders).toBe(rendersBefore);
  });

  it("force-overwrite 409 ok reloads the disk scene with no echo PUTs, shows the conflict notice, and does not re-render Excalidraw", async () => {
    vi.useFakeTimers();
    const { fetchMock } = mountEditor();
    let putCount = 0;
    fetchMock.mockImplementation(async (_input, init) => {
      if (init?.method === "PUT") {
        putCount += 1;
        if (putCount === 1) {
          return new Response(
            JSON.stringify({
              status: "ok",
              revision: 3,
              content: remoteScene,
            }),
            { status: 409 },
          );
        }
        return new Response(JSON.stringify({ status: "ok", revision: 4 }), {
          status: 200,
        });
      }
      return new Response(
        JSON.stringify({
          status: "ok",
          revision: 1,
          content: rawScene,
          testDebounceMs: 20,
        }),
        { status: 200 },
      );
    });

    const scene = await loadInitialData();
    const appState = scene.appState as AppState;
    emitSseOpen();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    const rendersBefore = captured.renders;

    emitSseInvalid(2, "bad json");
    emitChange(movedElements(scene.elements, 40), appState, scene.files);

    fireEvent.click(screen.getByTestId("invalid-disk-overwrite"));
    fireEvent.click(screen.getByTestId("invalid-disk-confirm"));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(20);
      await vi.advanceTimersByTimeAsync(0);
      await vi.advanceTimersByTimeAsync(100);
    });

    expect(screen.queryByTestId("invalid-disk-banner")).not.toBeInTheDocument();
    expect(excalidrawApi().getSceneElements()[0].x).toBe(90);
    expect(screen.getByTestId("conflict-notice")).toHaveAttribute(
      "data-revision",
      "3",
    );
    expect(badge()).toHaveAttribute("data-status", "connected");
    expect(putBodies(fetchMock)).toHaveLength(1);
    expect(captured.renders).toBe(rendersBefore);
  });

  it("force-overwrite 500 reappears with an inline error and a retry succeeds", async () => {
    vi.useFakeTimers();
    const { fetchMock } = mountEditor();
    let putCount = 0;
    fetchMock.mockImplementation(async (_input, init) => {
      if (init?.method === "PUT") {
        putCount += 1;
        if (putCount === 1) {
          return new Response(JSON.stringify({ error: "boom" }), {
            status: 500,
          });
        }
        return new Response(JSON.stringify({ status: "ok", revision: 3 }), {
          status: 200,
        });
      }
      return new Response(
        JSON.stringify({
          status: "ok",
          revision: 1,
          content: rawScene,
          testDebounceMs: 20,
        }),
        { status: 200 },
      );
    });

    const scene = await loadInitialData();
    const appState = scene.appState as AppState;
    emitSseOpen();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });

    emitSseInvalid(2, "bad json");
    emitChange(movedElements(scene.elements, 40), appState, scene.files);

    fireEvent.click(screen.getByTestId("invalid-disk-overwrite"));
    fireEvent.click(screen.getByTestId("invalid-disk-confirm"));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(20);
      await vi.advanceTimersByTimeAsync(0);
    });

    expect(screen.getByTestId("invalid-disk-banner")).toBeInTheDocument();
    expect(
      screen.getByTestId("invalid-disk-overwrite-error"),
    ).toHaveTextContent(/Overwrite failed/);
    expect(badge()).toHaveAttribute("data-status", "save-error");
    expect(excalidrawApi().updateScene).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId("invalid-disk-overwrite"));
    fireEvent.click(screen.getByTestId("invalid-disk-confirm"));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(20);
      await vi.advanceTimersByTimeAsync(0);
    });

    expect(screen.queryByTestId("invalid-disk-banner")).not.toBeInTheDocument();
    expect(badge()).toHaveAttribute("data-status", "saved");
    expect(putBodies(fetchMock)).toHaveLength(2);
    expect(putBodies(fetchMock)[1]).toMatchObject({
      baseRevision: 2,
      force: true,
    });
    expect(screen.queryByTestId("conflict-notice")).not.toBeInTheDocument();
  });

  it("shows the banner when opening an already-invalid file, blocks auto-saves, and force-overwrites to resume sync", async () => {
    vi.useFakeTimers();
    const { fetchMock } = mountEditor();
    let putCount = 0;
    fetchMock.mockImplementation(async (_input, init) => {
      if (init?.method === "PUT") {
        putCount += 1;
        return new Response(
          JSON.stringify({ status: "ok", revision: putCount + 1 }),
          { status: 200 },
        );
      }
      return new Response(
        JSON.stringify({
          status: "invalid",
          revision: 1,
          error: "bad json",
          testDebounceMs: 20,
        }),
        { status: 200 },
      );
    });

    const initialData = captured.props?.initialData as
      | (() => Promise<RestoredDataState | null>)
      | undefined;
    if (!initialData) {
      throw new Error("Excalidraw initialData was not provided");
    }
    const loaded = await act(() => initialData());
    expect(loaded).toBeNull();

    emitSseOpen();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    const rendersBefore = captured.renders;

    expect(screen.getByTestId("invalid-disk-banner")).toBeInTheDocument();
    expect(badge()).toHaveAttribute("data-status", "paused");

    const drawn = restore(rawScene as never, null, null);
    emitChange(
      movedElements(drawn.elements, 40),
      drawn.appState as AppState,
      drawn.files,
    );
    await act(async () => {
      await vi.advanceTimersByTimeAsync(100);
    });
    expect(putBodies(fetchMock)).toHaveLength(0);
    expect(screen.getByTestId("invalid-disk-banner")).toBeInTheDocument();

    fireEvent.click(screen.getByTestId("invalid-disk-overwrite"));
    fireEvent.click(screen.getByTestId("invalid-disk-confirm"));
    expect(screen.queryByTestId("invalid-disk-banner")).not.toBeInTheDocument();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(badge()).toHaveAttribute("data-status", "saved");
    expect(putBodies(fetchMock)).toHaveLength(1);
    expect(putBodies(fetchMock)[0]).toMatchObject({
      baseRevision: 1,
      force: true,
    });
    expect(putBodies(fetchMock)[0].content.elements[0].x).toBe(40);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(DEFAULT_SAVED_SETTLE_MS);
    });
    expect(badge()).toHaveAttribute("data-status", "connected");

    emitChange(
      movedElements(excalidrawApi().getSceneElements(), 120),
      drawn.appState as AppState,
      drawn.files,
    );
    await act(async () => {
      await vi.advanceTimersByTimeAsync(20);
    });
    expect(putBodies(fetchMock)).toHaveLength(2);
    expect(putBodies(fetchMock)[1].baseRevision).toBe(2);
    expect(captured.renders).toBe(rendersBefore);
  });

  it("posts live selection and viewport without PUTs or Excalidraw re-renders", async () => {
    vi.useFakeTimers();
    const { fetchMock } = mountEditor();
    const scene = await loadInitialData();
    const appState = scene.appState as AppState;
    const rendersBefore = captured.renders;

    emitChange(
      scene.elements,
      {
        ...appState,
        scrollX: -50,
        scrollY: 25,
        width: 1000,
        height: 800,
        zoom: { value: 2 as AppState["zoom"]["value"] },
        selectedElementIds: { r1: true },
      },
      scene.files,
    );

    await act(async () => {
      await vi.advanceTimersByTimeAsync(DEFAULT_SELECTION_DEBOUNCE_MS);
    });

    expect(putBodies(fetchMock)).toHaveLength(0);
    expect(captured.renders).toBe(rendersBefore);
    expect(selectionPosts(fetchMock)).toEqual([
      {
        selectedElementIds: ["r1"],
        viewport: { x: 50, y: -25, width: 500, height: 400, zoom: 2 },
      },
    ]);
  });

  it("reports selection cleanly under StrictMode without extra renders", async () => {
    vi.useFakeTimers();
    const { fetchMock, unmount } = mountEditor(true);
    const scene = await loadInitialData();
    const appState = scene.appState as AppState;
    const rendersBefore = captured.renders;

    emitChange(
      scene.elements,
      {
        ...appState,
        scrollX: 0,
        scrollY: 0,
        width: 800,
        height: 600,
        zoom: { value: 1 as AppState["zoom"]["value"] },
        selectedElementIds: { r1: true },
      },
      scene.files,
    );

    await act(async () => {
      await vi.advanceTimersByTimeAsync(DEFAULT_SELECTION_DEBOUNCE_MS);
    });

    expect(putBodies(fetchMock)).toHaveLength(0);
    expect(captured.renders).toBe(rendersBefore);
    expect(selectionPosts(fetchMock)).toHaveLength(1);

    // Pending selection post is cancelled on unmount.
    emitChange(
      scene.elements,
      { ...appState, selectedElementIds: {} },
      scene.files,
    );
    unmount();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(DEFAULT_SELECTION_DEBOUNCE_MS);
    });
    expect(selectionPosts(fetchMock)).toHaveLength(1);
  });
});

function restoreImage(): OrderedExcalidrawElement[] {
  return restore(
    {
      elements: [
        {
          id: "i1",
          type: "image",
          fileId: "f1",
          status: "saved",
          x: 200,
          y: 0,
          width: 100,
          height: 50,
          scale: [1, 1],
        },
      ] as never,
      appState: {} as never,
      files: {},
    },
    null,
    null,
  ).elements;
}

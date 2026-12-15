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
  Device,
  ExcalidrawImperativeAPI,
  ExcalidrawProps,
  UIAppState,
} from "@excalidraw/excalidraw/types";
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import type { ReactNode } from "react";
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

type FakeOpenSidebar = { name: string; tab?: string } | null;

type FakeExcalidrawAPI = {
  readonly updateScene: Mock;
  readonly addFiles: Mock;
  readonly getFiles: Mock;
  readonly getAppState: Mock;
  readonly scrollToContent: Mock;
  readonly setToast: Mock;
  readonly toggleSidebar: Mock;
  readonly getSceneElements: () => readonly OrderedExcalidrawElement[];
  readonly setSyncedScene: (
    elements: readonly OrderedExcalidrawElement[],
    appState: AppState,
    files: BinaryFiles,
  ) => void;
  readonly setOpenSidebarAppState: (next: FakeOpenSidebar) => void;
};

const desktopDevice: Device = {
  viewport: { isMobile: false, isLandscape: false },
  editor: { isMobile: false, canFitSidebar: true },
  isTouchScreen: false,
};

const mobileDevice: Device = {
  viewport: { isMobile: true, isLandscape: false },
  editor: { isMobile: true, canFitSidebar: false },
  isTouchScreen: true,
};

const captured = vi.hoisted(() => ({
  props: null as ExcalidrawProps | null,
  api: null as FakeExcalidrawAPI | null,
  renders: 0,
  device: {
    viewport: { isMobile: false, isLandscape: false },
    editor: { isMobile: false, canFitSidebar: true },
    isTouchScreen: false,
  } as Device,
  setDevice: null as ((device: Device) => void) | null,
  openSidebar: null as FakeOpenSidebar,
  setOpenSidebar: null as
    | ((
        next: FakeOpenSidebar | ((prev: FakeOpenSidebar) => FakeOpenSidebar),
      ) => void)
    | null,
  emitApiOnce: false,
}));

vi.mock("@excalidraw/excalidraw", async (importOriginal) => {
  const actual =
    await importOriginal<typeof import("@excalidraw/excalidraw")>();
  const React = await import("react");
  const TestDeviceContext = React.createContext<Device>(captured.device);
  const TestSidebarContext = React.createContext<{
    openSidebar: FakeOpenSidebar;
    setOpenSidebar: (
      next: FakeOpenSidebar | ((prev: FakeOpenSidebar) => FakeOpenSidebar),
    ) => void;
  }>({
    openSidebar: null,
    setOpenSidebar: () => {},
  });
  const TestSidebarHeaderContext = React.createContext<{
    onClose: () => void;
    docked?: boolean;
    onDock?: (docked: boolean) => void;
  }>({ onClose: () => {} });

  const Sidebar = Object.assign(
    ({
      name,
      docked,
      onDock,
      children,
    }: {
      name: string;
      docked?: boolean;
      onDock?: (docked: boolean) => void;
      children: ReactNode;
    }) => {
      const { openSidebar, setOpenSidebar } =
        React.useContext(TestSidebarContext);
      if (openSidebar?.name !== name) {
        return null;
      }
      return React.createElement(
        TestSidebarHeaderContext.Provider,
        {
          value: {
            onClose: () => setOpenSidebar(null),
            docked,
            onDock,
          },
        },
        React.createElement(
          "aside",
          {
            "data-testid": `sidebar-${name}`,
            "data-docked": String(Boolean(docked)),
          },
          children,
        ),
      );
    },
    {
      Header: ({ children }: { children?: ReactNode }) => {
        const { onClose, docked, onDock } = React.useContext(
          TestSidebarHeaderContext,
        );
        const device = React.useContext(TestDeviceContext);
        return React.createElement(
          "div",
          { "data-testid": "sidebar-header" },
          children,
          device.editor.canFitSidebar && onDock
            ? React.createElement(
                "button",
                {
                  type: "button",
                  "data-testid": "sidebar-dock",
                  "aria-pressed": String(Boolean(docked)),
                  onClick: () => onDock(!docked),
                },
                "Dock",
              )
            : null,
          React.createElement(
            "button",
            {
              type: "button",
              "aria-label": "Close",
              onClick: onClose,
            },
            "×",
          ),
        );
      },
    },
  );

  return {
    ...actual,
    Excalidraw: (props: ExcalidrawProps) => {
      captured.props = props;
      captured.renders += 1;
      const [device, setDevice] = React.useState<Device>(captured.device);
      const [openSidebar, setOpenSidebarState] =
        React.useState<FakeOpenSidebar>(null);
      const setOpenSidebar = React.useCallback(
        (
          next: FakeOpenSidebar | ((prev: FakeOpenSidebar) => FakeOpenSidebar),
        ) => {
          setOpenSidebarState((prev) => {
            const resolved = typeof next === "function" ? next(prev) : next;
            captured.openSidebar = resolved;
            captured.api?.setOpenSidebarAppState(resolved);
            return resolved;
          });
        },
        [],
      );
      captured.setDevice = setDevice;
      captured.setOpenSidebar = setOpenSidebar;
      const apiRef = React.useRef<FakeExcalidrawAPI | null>(null);
      if (apiRef.current === null) {
        apiRef.current = createFakeExcalidrawAPI(setOpenSidebar);
      }
      captured.api = apiRef.current;
      const apiEmittedRef = React.useRef(false);
      React.useEffect(() => {
        if (captured.emitApiOnce && apiEmittedRef.current) {
          return;
        }
        apiEmittedRef.current = true;
        props.excalidrawAPI?.(
          apiRef.current as unknown as ExcalidrawImperativeAPI,
        );
      }, [props.excalidrawAPI]);
      return React.createElement(
        TestDeviceContext.Provider,
        { value: device },
        React.createElement(
          TestSidebarContext.Provider,
          { value: { openSidebar, setOpenSidebar } },
          React.createElement(
            "div",
            { "data-testid": "excalidraw-canvas" },
            props.renderTopRightUI?.(device.editor.isMobile, {
              ...(apiRef.current.getAppState() as UIAppState),
              openSidebar,
            }),
            props.children,
          ),
        ),
      );
    },
    Footer: ({ children }: { children?: ReactNode }) => {
      const device = React.useContext(TestDeviceContext);
      if (device.editor.isMobile) {
        return null;
      }
      return React.createElement(
        "footer",
        { "data-testid": "excalidraw-footer" },
        React.createElement("div", { className: "footer-center" }, children),
        React.createElement(
          "button",
          { type: "button", "aria-label": "Help" },
          "?",
        ),
      );
    },
    Sidebar,
    useDevice: () => React.useContext(TestDeviceContext),
  };
});

function createFakeExcalidrawAPI(
  setOpenSidebar: (
    next: FakeOpenSidebar | ((prev: FakeOpenSidebar) => FakeOpenSidebar),
  ) => void,
): FakeExcalidrawAPI & {
  setOpenSidebarAppState: (next: FakeOpenSidebar) => void;
} {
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
    scrollToContent: vi.fn(
      (
        _target?: unknown,
        opts?: { fitToContent?: boolean; fitToViewport?: boolean },
      ) => {
        if (!opts?.fitToContent && !opts?.fitToViewport) {
          appState = { ...appState, scrollX: 12, scrollY: -8 };
        }
      },
    ),
    setToast: vi.fn(),
    toggleSidebar: vi.fn(
      ({
        name,
        tab,
        force,
      }: {
        name: string;
        tab?: string;
        force?: boolean;
      }) => {
        let opened = false;
        setOpenSidebar((prev) => {
          const nextName =
            force === undefined
              ? prev?.name === name && prev?.tab === tab
                ? null
                : name
              : force
                ? name
                : null;
          if (!nextName) {
            opened = false;
            return null;
          }
          opened = true;
          return tab ? { name: nextName, tab } : { name: nextName };
        });
        return opened;
      },
    ),
    getSceneElements: () => elements,
    setSyncedScene: (nextElements, nextAppState, nextFiles) => {
      elements = nextElements;
      appState = { ...nextAppState };
      files = nextFiles;
    },
    setOpenSidebarAppState: (next) => {
      appState = { ...appState, openSidebar: next };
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

function notesRequests(fetchMock: Mock<typeof fetch>) {
  return fetchMock.mock.calls.filter(([input]) =>
    String(input).startsWith("/api/notes"),
  );
}

function mountEditor(
  strict = false,
  onRender?: RenderNotificationHandler,
  device: Device = desktopDevice,
) {
  captured.device = device;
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
    captured.device = desktopDevice;
    captured.setDevice = null;
    captured.openSidebar = null;
    captured.setOpenSidebar = null;
    captured.emitApiOnce = false;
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

  it("places one unboxed live status in desktop footer before Help without editor re-renders", async () => {
    vi.useFakeTimers();
    mountEditor();
    const scene = await loadInitialData();
    const appState = scene.appState as AppState;

    const badges = screen.getAllByTestId("sync-status-badge");
    expect(badges).toHaveLength(1);
    const footer = screen.getByTestId("excalidraw-footer");
    const statusSlot = screen.getByTestId("sync-status-footer");
    const helpButton = screen.getByRole("button", { name: "Help" });
    expect(footer).toContainElement(statusSlot);
    expect(statusSlot).toHaveClass("ml-auto");
    expect(
      statusSlot.compareDocumentPosition(helpButton) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(badges[0]).toHaveAttribute("role", "status");
    expect(badges[0]).toHaveAttribute("aria-live", "polite");
    expect(badges[0]).toHaveAttribute("data-status", "connecting");
    expect(badges[0]).toHaveAttribute("data-revision", "1");
    expect(badges[0].className).not.toMatch(/\b(bg-|border|shadow|rounded)/);

    const rendersBefore = captured.renders;
    emitSseOpen();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(badge()).toHaveAttribute("data-status", "connected");
    expect(badge().querySelector('[aria-hidden="true"]')).toHaveClass(
      "bg-tone-success",
    );
    expect(badge().querySelector('[aria-hidden="true"]')).not.toHaveClass(
      "animate-pulse",
    );

    emitChange(scene.elements, appState, scene.files);
    emitChange(movedElements(scene.elements, 40), appState, scene.files);
    expect(badge()).toHaveAttribute("data-status", "saving");
    expect(badge().querySelector('[aria-hidden="true"]')).toHaveClass(
      "bg-tone-info",
      "animate-pulse",
    );

    await act(async () => {
      await vi.advanceTimersByTimeAsync(20);
    });
    expect(badge()).toHaveAttribute("data-status", "saved");
    expect(badge()).toHaveAttribute("data-revision", "2");

    emitSseError(false);
    expect(badge()).toHaveAttribute("data-status", "reconnecting");
    expect(badge().querySelector('[aria-hidden="true"]')).toHaveClass(
      "bg-tone-warning",
      "animate-pulse",
    );

    expect(captured.renders).toBe(rendersBefore);
  });

  it("places one live status above mobile bottom controls and safe area when mobile", async () => {
    mountEditor(false, undefined, mobileDevice);
    await loadInitialData();

    expect(screen.queryByTestId("excalidraw-footer")).not.toBeInTheDocument();
    const badges = screen.getAllByTestId("sync-status-badge");
    expect(badges).toHaveLength(1);
    const overlay = screen.getByTestId("sync-status-mobile-overlay");
    expect(overlay).toContainElement(badges[0]);
    expect(overlay.className).toContain("--sab");
    expect(overlay).toHaveClass("pointer-events-none");
    expect(badges[0]).toHaveAttribute("role", "status");
    expect(badges[0]).toHaveAttribute("aria-live", "polite");
    expect(badges[0]).toHaveAttribute("data-revision", "1");

    act(() => {
      captured.setDevice?.(desktopDevice);
    });
    expect(
      screen.queryByTestId("sync-status-mobile-overlay"),
    ).not.toBeInTheDocument();
    expect(screen.getAllByTestId("sync-status-badge")).toHaveLength(1);
    expect(screen.getByTestId("excalidraw-footer")).toContainElement(badge());
  });

  it("receives early notes frames while closed via one live stream with no bootstrap GET, PUT, or parent rerenders", async () => {
    const { fetchMock } = mountEditor();
    await loadInitialData();
    const rendersBefore = captured.renders;

    expect(FakeEventSource.instances).toHaveLength(1);
    expect(notesRequests(fetchMock)).toHaveLength(0);
    expect(screen.getByTestId("notes-trigger")).toHaveTextContent("Notes");
    expect(
      screen.queryByTestId("sidebar-excaly-notes"),
    ).not.toBeInTheDocument();

    emitSseOpen();
    act(() =>
      source().emitNotes({
        notes: [
          {
            id: "n1",
            elementIds: ["r1"],
            body: "First note",
            createdAt: "2026-01-01T00:00:00Z",
          },
          {
            id: "n2",
            elementIds: ["r1"],
            body: "Second note",
            createdAt: "2026-01-01T00:01:00Z",
          },
        ],
      }),
    );

    expect(screen.getByTestId("notes-trigger")).toHaveTextContent("Notes (2)");
    expect(notesRequests(fetchMock)).toHaveLength(0);
    expect(putBodies(fetchMock)).toHaveLength(0);
    expect(captured.renders).toBe(rendersBefore);

    fireEvent.click(screen.getByTestId("notes-trigger"));
    const sidebar = screen.getByTestId("sidebar-excaly-notes");
    expect(sidebar).toHaveAttribute("data-docked", "true");
    const cards = screen.getAllByTestId("note-card");
    expect(cards.map((card) => card.getAttribute("data-note-id"))).toEqual([
      "n1",
      "n2",
    ]);

    act(() => source().emitNotes({ notes: [] }));
    expect(screen.getByTestId("notes-trigger")).toHaveTextContent("Notes (0)");
    expect(screen.getByTestId("notes-empty")).toBeInTheDocument();
    expect(putBodies(fetchMock)).toHaveLength(0);
  });

  it("supports switching between Notes and Library, repeat loads, and StrictMode API reattach", async () => {
    captured.emitApiOnce = true;
    const { fetchMock, unmount } = mountEditor(true);
    await loadInitialData();

    emitSseOpen();
    act(() =>
      source().emitNotes({
        notes: [
          {
            id: "n1",
            elementIds: ["r1"],
            body: "Persisted note",
            createdAt: "2026-01-01T00:00:00Z",
          },
        ],
      }),
    );

    fireEvent.click(screen.getByTestId("notes-trigger"));
    expect(screen.getByTestId("sidebar-excaly-notes")).toBeInTheDocument();
    expect(screen.getByTestId("notes-trigger")).toHaveAttribute(
      "aria-expanded",
      "true",
    );

    act(() => {
      captured.setOpenSidebar?.({ name: "default", tab: "library" });
    });
    expect(
      screen.queryByTestId("sidebar-excaly-notes"),
    ).not.toBeInTheDocument();
    expect(screen.getByTestId("notes-trigger")).toHaveAttribute(
      "aria-expanded",
      "false",
    );

    await loadInitialData();
    expect(screen.getByTestId("notes-trigger")).toHaveTextContent("Notes (1)");
    fireEvent.click(screen.getByTestId("notes-trigger"));
    expect(screen.getByTestId("sidebar-excaly-notes")).toBeInTheDocument();
    expect(screen.getByTestId("note-card")).toHaveTextContent("Persisted note");
    expect(FakeEventSource.instances).toHaveLength(1);
    expect(notesRequests(fetchMock)).toHaveLength(0);

    unmount();
    expect(
      FakeEventSource.instances.every(
        (candidate) => candidate.readyState === 2,
      ),
    ).toBe(true);
  });

  it("shows live bound text, frame names, duplicate labels, handles remote renames/deletes, and focuses without zoom or PUTs", async () => {
    vi.useFakeTimers();
    const { fetchMock } = mountEditor();
    const scene = restore(
      {
        elements: [
          {
            id: "r1",
            type: "rectangle",
            x: 0,
            y: 0,
            width: 100,
            height: 60,
            boundElements: [{ id: "t1", type: "text" }],
          },
          {
            id: "t1",
            type: "text",
            x: 10,
            y: 10,
            width: 80,
            height: 20,
            text: "Gateway",
            originalText: "Gateway",
            containerId: "r1",
          },
          {
            id: "r2",
            type: "rectangle",
            x: 200,
            y: 0,
            width: 100,
            height: 60,
            boundElements: [{ id: "t2", type: "text" }],
          },
          {
            id: "t2",
            type: "text",
            x: 210,
            y: 10,
            width: 80,
            height: 20,
            text: "Gateway",
            originalText: "Gateway",
            containerId: "r2",
          },
          {
            id: "f1",
            type: "frame",
            x: 0,
            y: 100,
            width: 300,
            height: 200,
            name: "Checkout",
          },
        ] as never,
        appState: {
          viewBackgroundColor: "#ffffff",
          zoom: { value: 1.5 as AppState["zoom"]["value"] },
          selectedGroupIds: { g1: true },
          editingGroupId: "g1" as AppState["editingGroupId"],
          selectedLinearElement: {
            elementId: "a1",
          } as AppState["selectedLinearElement"],
          editingLinearElement: {
            elementId: "a1",
          } as AppState["editingLinearElement"],
        } as never,
        files: {},
      },
      null,
      null,
    );
    fetchMock.mockImplementation(async (input, init) => {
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
          content: {
            elements: scene.elements,
            appState: { viewBackgroundColor: "#ffffff" },
            files: {},
          },
          testDebounceMs: 20,
        }),
        { status: 200 },
      );
    });

    const loaded = await loadInitialData();
    const appState = {
      ...(loaded.appState as AppState),
      zoom: { value: 1.5 as AppState["zoom"]["value"] },
      selectedGroupIds: { g1: true },
      editingGroupId: "g1" as AppState["editingGroupId"],
      selectedLinearElement: {
        elementId: "a1",
      } as AppState["selectedLinearElement"],
      editingLinearElement: {
        elementId: "a1",
      } as AppState["editingLinearElement"],
    };
    emitChange(loaded.elements, appState, loaded.files);
    emitSseOpen();
    act(() =>
      source().emitNotes({
        notes: [
          {
            id: "n1",
            elementIds: ["r1", "r2", "f1", "missing-id"],
            body: "Verify labels",
            createdAt: "2026-01-01T00:00:00Z",
          },
        ],
      }),
    );

    fireEvent.click(screen.getByTestId("notes-trigger"));
    const chips = screen.getAllByTestId("note-target-chip");
    expect(chips[0]).toHaveTextContent("Gateway (r1)");
    expect(chips[1]).toHaveTextContent("Gateway (r2)");
    expect(chips[2]).toHaveTextContent("Checkout (f1)");
    expect(screen.getByTestId("note-target-more")).toHaveTextContent(
      "and 1 more (missing-id)",
    );

    // Pan/zoom with new array reference does not re-render Excalidraw or lose labels.
    const rendersBeforePan = captured.renders;
    emitChange(
      [...loaded.elements],
      { ...appState, scrollX: 300 },
      loaded.files,
    );
    expect(captured.renders).toBe(rendersBeforePan);

    // Click focus -> selects survivors with CaptureUpdateAction.NEVER, clears group/linear, scrolls objects without fit flags or zoom change.
    fireEvent.click(screen.getByTestId("note-focus-button"));
    const updateArg = excalidrawApi().updateScene.mock.calls.at(-1)?.[0] as {
      elements?: unknown;
      appState: Record<string, unknown>;
      captureUpdate: unknown;
    };
    expect(updateArg.elements).toBeUndefined();
    expect(updateArg.appState).toEqual({
      selectedElementIds: { r1: true, r2: true, f1: true },
      selectedGroupIds: {},
      editingGroupId: null,
      selectedLinearElement: null,
      editingLinearElement: null,
    });
    const scrollArg = excalidrawApi().scrollToContent.mock.calls.at(-1);
    expect(
      (scrollArg?.[0] as { id: string }[] | undefined)?.map((el) => el.id),
    ).toEqual(["r1", "r2", "f1"]);
    expect(scrollArg?.[1]).toEqual({ animate: false });
    expect(excalidrawApi().getAppState().zoom.value).toBe(1.5);
    expect(screen.getByTestId("note-card")).toHaveAttribute(
      "data-active",
      "true",
    );
    expect(screen.getByTestId("notes-focus-notice")).toHaveTextContent(
      "Focused 3 of 4 targets (1 missing: missing-id).",
    );

    // Selection still reports normally via /api/selection without file PUTs.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(DEFAULT_SELECTION_DEBOUNCE_MS);
    });
    expect(selectionPosts(fetchMock).at(-1)?.selectedElementIds).toEqual([
      "f1",
      "r1",
      "r2",
    ]);
    expect(putBodies(fetchMock)).toHaveLength(0);

    // Canvas selection change clears stale active card indication.
    emitChange(
      loaded.elements,
      { ...appState, selectedElementIds: {} },
      loaded.files,
    );
    expect(screen.getByTestId("note-card")).toHaveAttribute(
      "data-active",
      "false",
    );

    // Remote SSE rename and deletion update chips live without PUTs.
    emitSse(
      {
        elements: loaded.elements
          .filter((el) => el.id !== "f1")
          .map((el) =>
            el.id === "t1"
              ? {
                  ...el,
                  text: "Edge Proxy",
                  originalText: "Edge Proxy",
                  version: el.version + 1,
                  versionNonce: el.versionNonce + 1,
                }
              : el,
          ),
        appState: { viewBackgroundColor: "#ffffff" },
        files: {},
      },
      2,
    );
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    const updatedChips = screen.getAllByTestId("note-target-chip");
    expect(updatedChips[0]).toHaveTextContent("Edge Proxy (r1)");
    expect(updatedChips[2]).toHaveAttribute("data-missing", "true");
    expect(putBodies(fetchMock)).toHaveLength(0);
  });

  it("deletes a note through inline confirmation and SSE reconciliation with zero file PUTs or parent rerenders", async () => {
    const { fetchMock } = mountEditor();
    fetchMock.mockImplementation(async (input, init) => {
      if (input === "/api/notes/n1" && init?.method === "DELETE") {
        return new Response(null, { status: 204 });
      }
      if (input === "/api/selection" && init?.method === "POST") {
        return new Response(null, { status: 204 });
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

    await loadInitialData();
    emitSseOpen();
    act(() =>
      source().emitNotes({
        notes: [
          {
            id: "n1",
            elementIds: ["r1"],
            body: "Delete me",
            createdAt: "2026-01-01T00:00:00Z",
          },
        ],
      }),
    );

    fireEvent.click(screen.getByTestId("notes-trigger"));
    const rendersBefore = captured.renders;
    fireEvent.click(screen.getByTestId("note-delete-button"));
    await act(async () => {
      fireEvent.click(screen.getByTestId("note-delete-confirm"));
    });

    expect(
      fetchMock.mock.calls.filter(
        ([url, init]) => url === "/api/notes/n1" && init?.method === "DELETE",
      ),
    ).toHaveLength(1);
    // List is still preserved until SSE confirms absence.
    expect(screen.getByTestId("note-card")).toBeInTheDocument();
    expect(screen.getByTestId("notes-updating-banner")).toBeInTheDocument();

    act(() => source().emitNotes({ notes: [] }));
    expect(screen.getByTestId("notes-empty")).toBeInTheDocument();
    expect(putBodies(fetchMock)).toHaveLength(0);
    expect(captured.renders).toBe(rendersBefore);
  });

  it("handles N shortcut cleanly: ignores editing/dialogs/modifiers/controls, toasts empty selection, and composes without PUTs", async () => {
    const { fetchMock } = mountEditor();
    fetchMock.mockImplementation(async (input, init) => {
      if (input === "/api/notes" && init?.method === "POST") {
        return new Response(
          JSON.stringify({
            id: "n-created",
            elementIds: ["r1"],
            body: "Needs alignment",
            createdAt: "2026-01-01T00:00:00Z",
          }),
          { status: 201 },
        );
      }
      if (input === "/api/selection" && init?.method === "POST") {
        return new Response(null, { status: 204 });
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
    act(() => source().emitNotes({ notes: [] }));

    const canvas = screen.getByTestId("excalidraw-canvas");

    // No selection -> toast without opening sidebar.
    fireEvent.keyDown(canvas, { key: "n" });
    expect(excalidrawApi().setToast).toHaveBeenCalledWith({
      message: "Select an element to add a note",
      closable: true,
    });
    expect(
      screen.queryByTestId("sidebar-excaly-notes"),
    ).not.toBeInTheDocument();

    // Select r1, but ignore modifiers, repeat, IME, controls, and SDK editing/dialog states.
    emitChange(
      scene.elements,
      { ...appState, selectedElementIds: { r1: true } },
      scene.files,
    );
    fireEvent.keyDown(canvas, { key: "n", ctrlKey: true });
    fireEvent.keyDown(canvas, { key: "n", shiftKey: true });
    fireEvent.keyDown(canvas, { key: "n", repeat: true });
    fireEvent.keyDown(canvas, { key: "n", keyCode: 229 });
    fireEvent.keyDown(screen.getByTestId("notes-trigger"), { key: "n" });

    excalidrawApi().setSyncedScene(
      scene.elements,
      {
        ...appState,
        selectedElementIds: { r1: true },
        editingTextElement: scene.elements[0] as never,
      },
      scene.files,
    );
    fireEvent.keyDown(canvas, { key: "n" });
    expect(
      screen.queryByTestId("sidebar-excaly-notes"),
    ).not.toBeInTheDocument();

    // Clean N press opens sidebar directly into composer and focuses textarea.
    excalidrawApi().setSyncedScene(
      scene.elements,
      { ...appState, selectedElementIds: { r1: true } },
      scene.files,
    );
    fireEvent.keyDown(canvas, { key: "n" });
    expect(screen.getByTestId("sidebar-excaly-notes")).toBeInTheDocument();
    const input = screen.getByTestId("note-composer-input");
    expect(input).toHaveFocus();

    // Typing 'n' inside the composer textarea is not hijacked by the shortcut.
    fireEvent.keyDown(input, { key: "n" });
    fireEvent.change(input, { target: { value: "Needs alignment" } });

    await act(async () => {
      fireEvent.click(screen.getByTestId("note-composer-save"));
    });
    expect(screen.getByTestId("notes-updating-banner")).toBeInTheDocument();
    act(() =>
      source().emitNotes({
        notes: [
          {
            id: "n-created",
            elementIds: ["r1"],
            body: "Needs alignment",
            createdAt: "2026-01-01T00:00:00Z",
          },
        ],
      }),
    );
    expect(screen.getByTestId("note-card")).toHaveTextContent(
      "Needs alignment",
    );
    expect(putBodies(fetchMock)).toHaveLength(0);
  });

  it("isolates review lifecycle, render notifications, and review failures from file sync while saving real edits and surviving remote reload", async () => {
    vi.useFakeTimers();
    const writeText = vi.fn(async () => {});
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText },
    });
    exportScene.mockResolvedValue({
      blob: new Blob(["png"], { type: "image/png" }),
      width: 100,
      height: 50,
    });

    const { fetchMock, unmount } = mountEditor();
    let submitCalls = 0;
    fetchMock.mockImplementation(async (input, init) => {
      if (input === "/api/render/req-1/input") {
        return new Response(JSON.stringify(renderInputBody), { status: 200 });
      }
      if (input === "/api/render/req-1/result" && init?.method === "POST") {
        return new Response(null, { status: 204 });
      }
      if (input === "/api/selection" && init?.method === "POST") {
        return new Response(null, { status: 204 });
      }
      if (input === "/api/review/submit" && init?.method === "POST") {
        submitCalls += 1;
        if (submitCalls === 1) {
          return new Response(JSON.stringify({ delivered: false }), {
            status: 200,
          });
        }
        return new Response(JSON.stringify({ error: "review unavailable" }), {
          status: 503,
        });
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

    const scene = await loadInitialData();
    const appState = scene.appState as AppState;
    emitChange(scene.elements, appState, scene.files);
    emitSseOpen();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });

    expect(FakeEventSource.instances).toHaveLength(1);
    const rendersBefore = captured.renders;

    // 1. Review-only work: SSE notes (closed) -> open drawer -> focus -> copy -> submit no-waiter -> clear -> fallback copy -> Try again.
    act(() =>
      source().emitNotes({
        notes: [
          {
            id: "n1",
            elementIds: ["r1"],
            body: "Check bounds",
            createdAt: "2026-01-01T00:00:00Z",
          },
        ],
      }),
    );
    expect(captured.renders).toBe(rendersBefore);
    fireEvent.click(screen.getByTestId("notes-trigger"));
    const rendersWhileOpen = captured.renders;
    fireEvent.click(screen.getByTestId("note-focus-button"));
    fireEvent.click(screen.getByTestId("notes-done-reviewing-button"));
    fireEvent.change(screen.getByTestId("verdict-select"), {
      target: { value: "changes_requested" },
    });
    fireEvent.change(screen.getByTestId("verdict-global-note"), {
      target: { value: "Update bounds" },
    });

    await act(async () => {
      fireEvent.click(screen.getByTestId("verdict-copy-button"));
    });
    expect(writeText).toHaveBeenCalledTimes(1);

    await act(async () => {
      fireEvent.click(screen.getByTestId("verdict-submit-button"));
    });
    expect(screen.getByTestId("verdict-fallback-banner")).toHaveAttribute(
      "data-reason",
      "no_waiter",
    );

    // Clear notes via SSE and handle render notification concurrently without breaking fallback or triggering PUTs.
    act(() => {
      source().emitNotes({ notes: [] });
      source().emitRender({ requestId: "req-1" });
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(renderPosts(fetchMock)).toHaveLength(1);

    await act(async () => {
      fireEvent.click(screen.getByTestId("verdict-copy-button"));
    });
    expect(writeText).toHaveBeenLastCalledWith(
      expect.stringContaining('1. targets=["r1"] body="Check bounds"'),
    );

    fireEvent.click(screen.getByTestId("verdict-try-again-button"));
    expect(screen.getByTestId("verdict-select")).toHaveValue(
      "changes_requested",
    );

    // 2. Review failure (503) degrades only review freshness, leaving file sync connected and zero PUTs.
    await act(async () => {
      fireEvent.click(screen.getByTestId("verdict-submit-button"));
    });
    expect(screen.getByTestId("verdict-submit-error")).toHaveTextContent(
      "review unavailable",
    );
    expect(badge()).toHaveAttribute("data-status", "connected");

    await act(async () => {
      await vi.advanceTimersByTimeAsync(100);
    });
    expect(putBodies(fetchMock)).toHaveLength(0);

    // 3. Real edit while review is active saves via one ordinary debounced PUT without losing review draft.
    emitChange(movedElements(scene.elements, 55), appState, scene.files);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(20);
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(putBodies(fetchMock)).toHaveLength(1);
    expect(putBodies(fetchMock)[0]).toMatchObject({
      baseRevision: 1,
      force: false,
    });
    expect(putBodies(fetchMock)[0].content.elements[0].x).toBe(55);
    expect(screen.getByTestId("verdict-global-note")).toHaveValue(
      "Update bounds",
    );

    // 4. Remote reload updates the canvas with no echo PUTs and preserves active review UI.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(DEFAULT_SAVED_SETTLE_MS);
    });
    emitSse(remoteScene, 3);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(excalidrawApi().getSceneElements()[0].x).toBe(90);
    expect(screen.getByTestId("verdict-select")).toHaveValue(
      "changes_requested",
    );
    expect(putBodies(fetchMock)).toHaveLength(1);

    // 5. Cleanup closes the single EventSource and never triggers extra Excalidraw rerenders.
    expect(FakeEventSource.instances).toHaveLength(1);
    expect(captured.renders).toBe(rendersWhileOpen);
    unmount();
    expect(FakeEventSource.instances[0].readyState).toBe(2);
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

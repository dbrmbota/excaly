import { restore } from "@excalidraw/excalidraw";
import type { RestoredDataState } from "@excalidraw/excalidraw/data/restore";
import type {
  FileId,
  OrderedExcalidrawElement,
} from "@excalidraw/excalidraw/element/types";
import type {
  AppState,
  BinaryFiles,
  DataURL,
  ExcalidrawProps,
} from "@excalidraw/excalidraw/types";
import { act, render, waitFor } from "@testing-library/react";
import { StrictMode } from "react";
import type { Mock } from "vitest";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ExcalidrawEditor } from "@/components/ExcalidrawEditor";

const captured = vi.hoisted(() => ({
  props: null as ExcalidrawProps | null,
}));

vi.mock("@excalidraw/excalidraw", async (importOriginal) => {
  const actual =
    await importOriginal<typeof import("@excalidraw/excalidraw")>();
  const React = await import("react");
  return {
    ...actual,
    Excalidraw: (props: ExcalidrawProps) => {
      captured.props = props;
      return React.createElement("canvas", {
        "data-testid": "excalidraw-canvas",
      });
    },
  };
});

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

function stubFetch(): Mock<typeof fetch> {
  const fetchMock = vi.fn<typeof fetch>(async (_input, init) => {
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

function mountEditor(strict = false) {
  const fetchMock = stubFetch();
  const view = render(
    strict ? (
      <StrictMode>
        <ExcalidrawEditor />
      </StrictMode>
    ) : (
      <ExcalidrawEditor />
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

function emitChange(
  elements: readonly OrderedExcalidrawElement[],
  appState: AppState,
  files: BinaryFiles,
): void {
  act(() => {
    captured.props?.onChange?.(elements, appState, files);
  });
}

function wait(ms: number): Promise<void> {
  return act(() => new Promise<void>((resolve) => setTimeout(resolve, ms)));
}

describe("ExcalidrawEditor sync wiring", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    captured.props = null;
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

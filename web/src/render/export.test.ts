import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ids, rawElement, rawText } from "@/test/elements";
import {
  exportScene,
  MAX_PNG_AREA,
  MAX_PNG_AXIS,
  type RenderOptions,
} from "./export";

const sdk = vi.hoisted(() => ({
  exportToBlob: vi.fn(),
  exportToSvg: vi.fn(),
}));

vi.mock("@excalidraw/excalidraw", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@excalidraw/excalidraw")>()),
  exportToBlob: sdk.exportToBlob,
  exportToSvg: sdk.exportToSvg,
}));

type DimensionsFn = (
  width: number,
  height: number,
) => { width: number; height: number; scale?: number };

interface BlobCall {
  elements: { id: string }[];
  appState: Record<string, unknown>;
  files: Record<string, unknown>;
  exportingFrame: { id: string } | null;
  mimeType: string;
  maxWidthOrHeight?: number;
  getDimensions: DimensionsFn;
}

interface SvgCall {
  elements: { id: string }[];
  appState: Record<string, unknown>;
  files: Record<string, unknown>;
  exportingFrame: { id: string } | null;
  renderEmbeddables: boolean;
  getDimensions?: DimensionsFn;
}

const png: RenderOptions = { format: "png", scale: 1, background: "scene" };
const svg: RenderOptions = { format: "svg", scale: 1, background: "scene" };

function scene(extra: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    type: "excalidraw",
    version: 2,
    elements: [rawElement("rectangle", "box")],
    appState: { viewBackgroundColor: "#ffeeaa" },
    files: {},
    ...extra,
  };
}

function pngCall(): BlobCall {
  return sdk.exportToBlob.mock.calls[0][0] as BlobCall;
}

function svgCall(): SvgCall {
  return sdk.exportToSvg.mock.calls[0][0] as SvgCall;
}

function mockCanvasSize(width: number, height: number): void {
  sdk.exportToBlob.mockImplementation(async (opts: BlobCall) => {
    opts.getDimensions(width, height);
    return new Blob(["png"], { type: "image/png" });
  });
}

function svgElement(width: string, height: string): SVGSVGElement {
  const el = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  el.setAttribute("viewBox", "0 0 100 50");
  el.setAttribute("width", width);
  el.setAttribute("height", height);
  return el;
}

function setFontsReady(ready: Promise<unknown>): void {
  Object.defineProperty(document, "fonts", {
    configurable: true,
    value: { ready },
  });
}

beforeEach(() => {
  setFontsReady(Promise.resolve());
  mockCanvasSize(100, 50);
  sdk.exportToSvg.mockResolvedValue(svgElement("100", "50"));
});

afterEach(() => {
  vi.clearAllMocks();
  Reflect.deleteProperty(window, "EXCALIDRAW_ASSET_PATH");
  Reflect.deleteProperty(document, "fonts");
});

describe("exportScene setup", () => {
  it("configures bundled assets and waits for document fonts before exporting", async () => {
    let release: () => void = () => {};
    setFontsReady(
      new Promise<void>((resolve) => {
        release = resolve;
      }),
    );

    const pending = exportScene({ scene: scene(), options: png });
    await new Promise((resolve) => setTimeout(resolve, 10));
    expect(sdk.exportToBlob).not.toHaveBeenCalled();
    expect(window.EXCALIDRAW_ASSET_PATH).toBe("/bundle/excalidraw/");

    release();
    await pending;
    expect(sdk.exportToBlob).toHaveBeenCalledOnce();
  });

  it("does not mutate the supplied scene", async () => {
    const input = scene({
      elements: [rawText("t", "hi", { containerId: "gone" })],
    });
    const before = JSON.stringify(input);
    await exportScene({ scene: input, options: { ...png, elementIds: ["t"] } });
    expect(JSON.stringify(input)).toBe(before);
  });
});

describe("exportScene scene handling", () => {
  it("restores private data, drops deleted elements and passes files through", async () => {
    const files = {
      f1: {
        id: "f1",
        mimeType: "image/png",
        dataURL: "data:image/png;base64,AA==",
        created: 1,
      },
    };
    await exportScene({
      scene: scene({
        elements: [
          rawElement("rectangle", "live"),
          rawElement("rectangle", "dead", { isDeleted: true }),
          rawElement("image", "img", {
            fileId: "f1",
            status: "saved",
            scale: [1, 1],
          }),
          rawElement("freedraw", "stroke", {
            points: [
              [0, 0],
              [5, 5],
            ],
            pressures: [0.5, 0.5],
            simulatePressure: false,
          }),
        ],
        files,
      }),
      options: png,
    });

    const call = pngCall();
    expect(ids(call.elements)).toEqual(["live", "img", "stroke"]);
    expect(
      call.elements.every(
        (e) => typeof (e as { index?: unknown }).index === "string",
      ),
    ).toBe(true);
    expect(call.files).toEqual(files);
    expect(call.exportingFrame).toBeNull();
  });

  it("exports a blank scene without elements or errors", async () => {
    const image = await exportScene({
      scene: scene({ elements: [] }),
      options: png,
    });
    expect(pngCall().elements).toEqual([]);
    expect(image.blob.type).toBe("image/png");
  });

  it("passes every element plus the frame for frame exports", async () => {
    await exportScene({
      scene: scene({
        elements: [
          rawElement("frame", "frame", { name: "Arch" }),
          rawElement("rectangle", "inside", { frameId: "frame" }),
          rawElement("rectangle", "outside", { x: 999 }),
        ],
      }),
      options: { ...png, frame: "arch" },
    });
    expect(ids(pngCall().elements)).toEqual(["frame", "inside", "outside"]);
    expect(pngCall().exportingFrame?.id).toBe("frame");
  });

  it("passes only the requested elements and their labels for crops", async () => {
    await exportScene({
      scene: scene({
        elements: [
          rawElement("rectangle", "box", {
            boundElements: [{ type: "text", id: "label" }],
          }),
          rawText("label", "Box", { containerId: "box" }),
          rawElement("rectangle", "neighbor", { x: 400 }),
        ],
      }),
      options: { ...svg, elementIds: ["box"] },
    });
    expect(ids(svgCall().elements)).toEqual(["box", "label"]);
    expect(svgCall().exportingFrame).toBeNull();
  });

  it("fails before calling the SDK for unknown IDs and frames", async () => {
    await expect(
      exportScene({
        scene: scene(),
        options: { ...png, elementIds: ["box", "ghost"] },
      }),
    ).rejects.toThrow("elements not found: ghost");
    await expect(
      exportScene({ scene: scene(), options: { ...svg, frame: "ghost" } }),
    ).rejects.toThrow('frame "ghost" not found');
    expect(sdk.exportToBlob).not.toHaveBeenCalled();
    expect(sdk.exportToSvg).not.toHaveBeenCalled();
  });
});

describe("exportScene appState", () => {
  it.each([
    ["scene", true],
    ["transparent", false],
  ] as const)(
    "sets exportBackground for %s background and keeps the saved canvas color",
    async (background, expected) => {
      for (const format of ["png", "svg"] as const) {
        sdk.exportToBlob.mockClear();
        sdk.exportToSvg.mockClear();
        await exportScene({
          scene: scene(),
          options: { format, scale: 1, background },
        });
        const { appState } = format === "png" ? pngCall() : svgCall();
        expect(appState.exportBackground).toBe(expected);
        expect(appState.viewBackgroundColor).toBe("#ffeeaa");
      }
    },
  );

  it("falls back to the SDK default color when the scene has none", async () => {
    await exportScene({ scene: scene({ appState: undefined }), options: png });
    expect(pngCall().appState.viewBackgroundColor).toBe("#ffffff");
  });

  it("disables dark mode and scene embedding, and applies the scale", async () => {
    await exportScene({
      scene: scene({
        appState: {
          exportWithDarkMode: true,
          exportEmbedScene: true,
          theme: "dark",
        },
      }),
      options: { ...png, scale: 3 },
    });
    expect(pngCall().appState).toMatchObject({
      exportWithDarkMode: false,
      exportEmbedScene: false,
      exportScale: 3,
    });
  });
});

describe("exportScene PNG", () => {
  it("reports truncated scaled dimensions and hands the SDK dimensions plus scale", async () => {
    let returned: ReturnType<DimensionsFn> | undefined;
    sdk.exportToBlob.mockImplementation(async (opts: BlobCall) => {
      returned = opts.getDimensions(100.7, 50.2);
      return new Blob(["png"], { type: "image/png" });
    });

    const image = await exportScene({
      scene: scene(),
      options: { ...png, scale: 2 },
    });

    expect(returned).toEqual({ width: 201, height: 100, scale: 2 });
    expect(image.width).toBe(201);
    expect(image.height).toBe(100);
    expect(image.blob.type).toBe("image/png");
    expect(pngCall().mimeType).toBe("image/png");
  });

  it("never sets maxWidthOrHeight, which would override getDimensions", async () => {
    await exportScene({ scene: scene(), options: png });
    expect(pngCall()).not.toHaveProperty("maxWidthOrHeight");
  });

  it("accepts the largest allowed sizes", async () => {
    mockCanvasSize(MAX_PNG_AXIS, MAX_PNG_AREA / MAX_PNG_AXIS);
    const image = await exportScene({ scene: scene(), options: png });
    expect(image.width * image.height).toBe(MAX_PNG_AREA);
  });

  it.each([
    ["wide axis", MAX_PNG_AXIS + 1, 10],
    ["tall axis", 10, MAX_PNG_AXIS + 1],
    ["area", MAX_PNG_AXIS, MAX_PNG_AREA / MAX_PNG_AXIS + 1],
    ["infinite width", Number.POSITIVE_INFINITY, 10],
    ["NaN height", 10, Number.NaN],
    ["zero width", 0, 10],
    ["negative height", 10, -5],
  ])("rejects %s before allocating a canvas", async (_name, width, height) => {
    mockCanvasSize(width, height);
    await expect(exportScene({ scene: scene(), options: png })).rejects.toThrow(
      /PNG size .* (exceeds the limit .*crop.*lower --scale.*SVG|is not valid)/s,
    );
  });

  it("rejects scales that truncate to nothing", async () => {
    mockCanvasSize(100, 50);
    await expect(
      exportScene({ scene: scene(), options: { ...png, scale: 0.001 } }),
    ).rejects.toThrow("not valid");
  });

  it("applies the cap to the scaled size", async () => {
    mockCanvasSize(9000, 10);
    await expect(
      exportScene({ scene: scene(), options: { ...png, scale: 2 } }),
    ).rejects.toThrow("exceeds the limit");
  });

  it("fails if the SDK never asks for dimensions", async () => {
    sdk.exportToBlob.mockResolvedValue(
      new Blob(["png"], { type: "image/png" }),
    );
    await expect(exportScene({ scene: scene(), options: png })).rejects.toThrow(
      "did not report dimensions",
    );
  });
});

describe("exportScene SVG", () => {
  it("reports fractional root dimensions without rewriting the viewBox or applying PNG caps", async () => {
    sdk.exportToSvg.mockResolvedValue(svgElement("123456.5", "67.25"));

    const image = await exportScene({
      scene: scene(),
      options: { ...svg, scale: 1.5 },
    });

    expect(image.width).toBe(123456.5);
    expect(image.height).toBe(67.25);
    expect(image.blob.type).toBe("image/svg+xml");
    const markup = await image.blob.text();
    expect(markup).toContain('viewBox="0 0 100 50"');
    expect(markup).toContain('width="123456.5"');
    expect(svgCall().appState.exportScale).toBe(1.5);
    expect(svgCall().renderEmbeddables).toBe(false);
    expect(svgCall()).not.toHaveProperty("getDimensions");
    expect(sdk.exportToBlob).not.toHaveBeenCalled();
  });

  it.each([
    ["", "10"],
    ["abc", "10"],
    ["0", "10"],
    ["10", "-1"],
  ])("rejects invalid root dimensions %j x %j", async (width, height) => {
    sdk.exportToSvg.mockResolvedValue(svgElement(width, height));
    await expect(exportScene({ scene: scene(), options: svg })).rejects.toThrow(
      "invalid dimensions",
    );
  });
});

import { access, chmod, readFile, stat, writeFile } from "node:fs/promises";
import * as path from "node:path";
import type { Browser, Page, Response } from "@playwright/test";
import { expect } from "@playwright/test";
import type { DiskSnapshot, Point, PutTracker } from "./helpers";
import {
  assertNoUnexpectedWrites,
  makeRectangleElement,
  makeScene,
  makeTextElement,
  runInspectJSON,
  sampleStaticCanvasColor,
  snapshotDisk,
} from "./helpers";
import { validateJSONContract } from "./json-contracts";
import type { RunOptions, RunResult } from "./workspace";

const PNG_SIGNATURE = Buffer.from([
  0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
]);

export const REFERENCE_COLORS = {
  background: "#ffffff",
  red: "#e03131",
  blue: "#228be6",
  green: "#2f9e44",
} as const;

export interface RenderReport {
  readonly path: string;
  readonly format: string;
  readonly width: number;
  readonly height: number;
}

export interface Rect {
  readonly x: number;
  readonly y: number;
  readonly width: number;
  readonly height: number;
}

export interface PixelBounds {
  readonly minX: number;
  readonly minY: number;
  readonly maxX: number;
  readonly maxY: number;
  readonly count: number;
}

export interface ColorCounts {
  readonly total: number;
  readonly red: number;
  readonly blue: number;
  readonly green: number;
  readonly white: number;
  readonly dark: number;
  readonly transparent: number;
}

export interface PngInspection {
  readonly width: number;
  readonly height: number;
  readonly all: ColorCounts;
  readonly corners: ColorCounts;
  readonly regions: readonly ColorCounts[];
  readonly nonWhiteBounds: PixelBounds | null;
  readonly matchedAll: Readonly<Record<string, number>>;
  readonly matchedCorners: Readonly<Record<string, number>>;
}

export interface SvgInspection {
  readonly width: number;
  readonly height: number;
  readonly textContent: string;
  readonly all: ColorCounts;
  readonly corners: ColorCounts;
}

export interface BrowserMarkerProbe {
  readonly browserPath: string;
  readonly markerPath: string;
  assertNotLaunched(): Promise<void>;
}

export interface LiveRenderTrafficTracker {
  waitForNextPair(timeoutMs?: number): Promise<{ readonly requestId: string }>;
  dispose(): void;
}

export interface LiveEditorBaseline {
  readonly diskBefore: DiskSnapshot;
  readonly putCountBefore: number;
  readonly samplePoints: readonly Point[];
  readonly canvasColors: readonly string[];
  readonly revision: string;
  readonly selectedElementIds: readonly string[];
  readonly viewport: {
    readonly x: number;
    readonly y: number;
    readonly width: number;
    readonly height: number;
    readonly zoom: number;
  } | null;
}

export function buildReferenceScene(): string {
  const frame = {
    id: "frame-arch",
    type: "frame",
    x: 100,
    y: 100,
    width: 400,
    height: 300,
    angle: 0,
    strokeColor: "#bbb",
    backgroundColor: "transparent",
    fillStyle: "solid",
    strokeWidth: 2,
    strokeStyle: "solid",
    roughness: 0,
    opacity: 100,
    groupIds: [],
    frameId: null,
    index: "a0",
    roundness: null,
    seed: 101,
    version: 1,
    versionNonce: 102,
    isDeleted: false,
    boundElements: null,
    updated: 1,
    link: null,
    locked: false,
    name: "Arch",
  };
  const redBlock = makeRectangleElement("red-block", {
    x: 140,
    y: 140,
    width: 120,
    height: 100,
    backgroundColor: REFERENCE_COLORS.red,
    strokeColor: REFERENCE_COLORS.red,
    fillStyle: "solid",
    roughness: 0,
    roundness: null,
    frameId: "frame-arch",
    index: "a1",
  });
  const blueBox = makeRectangleElement("box", {
    x: 280,
    y: 140,
    width: 140,
    height: 100,
    backgroundColor: REFERENCE_COLORS.blue,
    strokeColor: REFERENCE_COLORS.blue,
    fillStyle: "solid",
    roughness: 0,
    roundness: null,
    frameId: "frame-arch",
    boundElements: [{ id: "box-label", type: "text" }],
    index: "a2",
  });
  const label = makeTextElement("box-label", "Hi", {
    x: 338,
    y: 177,
    width: 24,
    height: 25,
    fontSize: 20,
    textAlign: "center",
    verticalAlign: "middle",
    containerId: "box",
    frameId: "frame-arch",
    roughness: 0,
    roundness: null,
    index: "a3",
  });
  const greenMarker = makeRectangleElement("green-marker", {
    x: 620,
    y: 460,
    width: 120,
    height: 100,
    backgroundColor: REFERENCE_COLORS.green,
    strokeColor: REFERENCE_COLORS.green,
    fillStyle: "solid",
    roughness: 0,
    roundness: null,
    frameId: null,
    index: "a4",
  });
  return makeScene({
    viewBackgroundColor: REFERENCE_COLORS.background,
    elements: [frame, redBlock, blueBox, label, greenMarker],
  });
}

export async function createBrowserMarkerProbe(
  dir: string,
): Promise<BrowserMarkerProbe> {
  const markerPath = path.join(dir, "browser-launched.marker");
  const browserPath = path.join(dir, "fake-browser.sh");
  const script = [
    "#!/bin/sh",
    `printf launched > "${markerPath.replaceAll('"', '"')}"`,
    "exit 1",
    "",
  ].join("\n");
  await writeFile(browserPath, script, "utf8");
  await chmod(browserPath, 0o755);

  return {
    browserPath,
    markerPath,
    async assertNotLaunched(): Promise<void> {
      let launched = true;
      try {
        await access(markerPath);
      } catch {
        launched = false;
      }
      expect(
        launched,
        "headless browser fallback should not have launched",
      ).toBe(false);
    },
  };
}

export async function runRenderJSON(
  run: (args: readonly string[], options?: RunOptions) => Promise<RunResult>,
  args: readonly string[],
  expectedOutputPath: string,
  expectedFormat: "png" | "svg",
  runOptions?: RunOptions,
): Promise<RenderReport> {
  const res = await run(
    ["render", ...args, "-o", expectedOutputPath, "--json"],
    runOptions,
  );
  expect(res.code, `render stderr: ${res.stderr}`).toBe(0);
  expect(res.stderr).toBe("");
  const parsed: unknown = JSON.parse(res.stdout);
  validateJSONContract("render", parsed, "excaly render --json");
  const report = parsed as Partial<RenderReport>;
  expect(report.path).toBe(expectedOutputPath);
  expect(report.format).toBe(expectedFormat);
  expect(typeof report.width).toBe("number");
  expect(typeof report.height).toBe("number");
  expect(Number.isFinite(report.width)).toBe(true);
  expect(Number.isFinite(report.height)).toBe(true);
  expect(report.width).toBeGreaterThan(0);
  expect(report.height).toBeGreaterThan(0);
  const info = await stat(expectedOutputPath);
  expect(info.size).toBeGreaterThan(0);
  return report as RenderReport;
}

function classifyPixelsScript(
  width: number,
  height: number,
  data: Uint8ClampedArray,
  regions: readonly Rect[],
  matchHexColors: readonly string[] = [],
): {
  all: ColorCounts;
  corners: ColorCounts;
  regions: ColorCounts[];
  nonWhiteBounds: PixelBounds | null;
  matchedAll: Record<string, number>;
  matchedCorners: Record<string, number>;
} {
  const parsedTargets = matchHexColors.map((hex) => {
    const normalized = hex.startsWith("#") ? hex.slice(1) : hex;
    return {
      hex,
      r: Number.parseInt(normalized.slice(0, 2), 16),
      g: Number.parseInt(normalized.slice(2, 4), 16),
      b: Number.parseInt(normalized.slice(4, 6), 16),
    };
  });

  const countRect = (
    rx: number,
    ry: number,
    rw: number,
    rh: number,
  ): ColorCounts => {
    const x0 = Math.max(0, Math.floor(rx));
    const y0 = Math.max(0, Math.floor(ry));
    const x1 = Math.min(width, Math.ceil(rx + rw));
    const y1 = Math.min(height, Math.ceil(ry + rh));
    let total = 0;
    let red = 0;
    let blue = 0;
    let green = 0;
    let white = 0;
    let dark = 0;
    let transparent = 0;
    for (let py = y0; py < y1; py++) {
      for (let px = x0; px < x1; px++) {
        const idx = (py * width + px) * 4;
        const r = data[idx];
        const g = data[idx + 1];
        const b = data[idx + 2];
        const a = data[idx + 3];
        total++;
        if (a === 0) {
          transparent++;
          continue;
        }
        if (a >= 250 && r >= 250 && g >= 250 && b >= 250) {
          white++;
        } else if (a >= 200 && r <= 80 && g <= 80 && b <= 80) {
          dark++;
        } else if (a >= 200 && r >= 180 && g <= 90 && b <= 90) {
          red++;
        } else if (a >= 200 && b >= 180 && r <= 90 && g <= 180) {
          blue++;
        } else if (a >= 200 && g >= 130 && r <= 90 && b <= 110) {
          green++;
        }
      }
    }
    return { total, red, blue, green, white, dark, transparent };
  };

  let minX = width;
  let minY = height;
  let maxX = -1;
  let maxY = -1;
  let nonWhiteCount = 0;
  const matchedAll: Record<string, number> = {};
  const matchedCorners: Record<string, number> = {};
  for (const target of parsedTargets) {
    matchedAll[target.hex] = 0;
    matchedCorners[target.hex] = 0;
  }

  for (let py = 0; py < height; py++) {
    for (let px = 0; px < width; px++) {
      const idx = (py * width + px) * 4;
      const r = data[idx];
      const g = data[idx + 1];
      const b = data[idx + 2];
      const a = data[idx + 3];
      if (a >= 200 && (r < 220 || g < 220 || b < 220)) {
        nonWhiteCount++;
        if (px < minX) minX = px;
        if (py < minY) minY = py;
        if (px > maxX) maxX = px;
        if (py > maxY) maxY = py;
      }
      if (a >= 240) {
        for (const target of parsedTargets) {
          if (
            Math.abs(r - target.r) <= 12 &&
            Math.abs(g - target.g) <= 12 &&
            Math.abs(b - target.b) <= 12
          ) {
            matchedAll[target.hex]++;
          }
        }
      }
    }
  }

  const cornerCoords: readonly [number, number][] = [
    [0, 0],
    [Math.max(0, width - 1), 0],
    [0, Math.max(0, height - 1)],
    [Math.max(0, width - 1), Math.max(0, height - 1)],
  ];
  let cTotal = 0;
  let cRed = 0;
  let cBlue = 0;
  let cGreen = 0;
  let cWhite = 0;
  let cDark = 0;
  let cTransparent = 0;
  for (const [cx, cy] of cornerCoords) {
    const sample = countRect(cx, cy, 1, 1);
    cTotal += sample.total;
    cRed += sample.red;
    cBlue += sample.blue;
    cGreen += sample.green;
    cWhite += sample.white;
    cDark += sample.dark;
    cTransparent += sample.transparent;
    const idx = (cy * width + cx) * 4;
    const a = data[idx + 3];
    if (a >= 240) {
      const r = data[idx];
      const g = data[idx + 1];
      const b = data[idx + 2];
      for (const target of parsedTargets) {
        if (
          Math.abs(r - target.r) <= 12 &&
          Math.abs(g - target.g) <= 12 &&
          Math.abs(b - target.b) <= 12
        ) {
          matchedCorners[target.hex]++;
        }
      }
    }
  }

  return {
    all: countRect(0, 0, width, height),
    corners: {
      total: cTotal,
      red: cRed,
      blue: cBlue,
      green: cGreen,
      white: cWhite,
      dark: cDark,
      transparent: cTransparent,
    },
    regions: regions.map((r) => countRect(r.x, r.y, r.width, r.height)),
    nonWhiteBounds:
      nonWhiteCount > 0
        ? { minX, minY, maxX, maxY, count: nonWhiteCount }
        : null,
    matchedAll,
    matchedCorners,
  };
}

export async function inspectPngOnBlankPage(
  browser: Browser,
  pngPath: string,
  regions: readonly Rect[] = [],
  matchHexColors: readonly string[] = [],
): Promise<PngInspection> {
  const bytes = await readFile(pngPath);
  expect(bytes.length).toBeGreaterThan(24);
  expect(bytes.subarray(0, 8).equals(PNG_SIGNATURE)).toBe(true);
  const ihdrWidth = bytes.readUInt32BE(16);
  const ihdrHeight = bytes.readUInt32BE(20);
  expect(ihdrWidth).toBeGreaterThan(0);
  expect(ihdrHeight).toBeGreaterThan(0);

  const blank = await browser.newPage();
  try {
    const result = await blank.evaluate(
      async ({ base64, regions: rects, hexColors, classifySource }) => {
        const img = new Image();
        img.src = `data:image/png;base64,${base64}`;
        await img.decode();
        const canvas = document.createElement("canvas");
        canvas.width = img.naturalWidth;
        canvas.height = img.naturalHeight;
        const ctx = canvas.getContext("2d");
        if (ctx === null) {
          throw new Error("2d context unavailable");
        }
        ctx.drawImage(img, 0, 0);
        const imageData = ctx.getImageData(0, 0, canvas.width, canvas.height);
        const classify = new Function(
          `return (${classifySource})`,
        )() as typeof classifyPixelsScript;
        const stats = classify(
          canvas.width,
          canvas.height,
          imageData.data,
          rects,
          hexColors,
        );
        return {
          width: canvas.width,
          height: canvas.height,
          ...stats,
        };
      },
      {
        base64: bytes.toString("base64"),
        regions,
        hexColors: matchHexColors,
        classifySource: classifyPixelsScript.toString(),
      },
    );
    expect(result.width).toBe(ihdrWidth);
    expect(result.height).toBe(ihdrHeight);
    return result;
  } finally {
    await blank.close();
  }
}

export async function inspectSvgOnBlankPage(
  browser: Browser,
  svgPath: string,
): Promise<SvgInspection> {
  const svgText = await readFile(svgPath, "utf8");
  const blank = await browser.newPage();
  try {
    const result = await blank.evaluate(
      async ({ svg, classifySource }) => {
        const doc = new DOMParser().parseFromString(svg, "image/svg+xml");
        if (doc.querySelector("parsererror") !== null) {
          throw new Error("SVG XML parse error");
        }
        const root = doc.documentElement;
        if (root.tagName.toLowerCase() !== "svg") {
          throw new Error(`unexpected SVG root tag: ${root.tagName}`);
        }
        const width = Number(root.getAttribute("width"));
        const height = Number(root.getAttribute("height"));
        if (
          !Number.isFinite(width) ||
          width <= 0 ||
          !Number.isFinite(height) ||
          height <= 0
        ) {
          throw new Error(`invalid SVG dimensions: ${width} x ${height}`);
        }
        const textContent = root.textContent ?? "";

        const blob = new Blob([svg], { type: "image/svg+xml;charset=utf-8" });
        const blobUrl = URL.createObjectURL(blob);
        try {
          const img = new Image();
          img.src = blobUrl;
          await img.decode();
          const canvas = document.createElement("canvas");
          canvas.width = Math.max(1, Math.round(width));
          canvas.height = Math.max(1, Math.round(height));
          const ctx = canvas.getContext("2d");
          if (ctx === null) {
            throw new Error("2d context unavailable");
          }
          ctx.drawImage(img, 0, 0, canvas.width, canvas.height);
          const imageData = ctx.getImageData(0, 0, canvas.width, canvas.height);
          const classify = new Function(
            `return (${classifySource})`,
          )() as typeof classifyPixelsScript;
          const stats = classify(
            canvas.width,
            canvas.height,
            imageData.data,
            [],
          );
          return {
            width,
            height,
            textContent,
            all: stats.all,
            corners: stats.corners,
          };
        } finally {
          URL.revokeObjectURL(blobUrl);
        }
      },
      {
        svg: svgText,
        classifySource: classifyPixelsScript.toString(),
      },
    );
    return result;
  } finally {
    await blank.close();
  }
}

export function trackLiveRenderTraffic(page: Page): LiveRenderTrafficTracker {
  const inputStatusById = new Map<string, number>();
  const completedIds: string[] = [];
  let cursor = 0;
  const waiters: Array<{
    resolve: (value: { readonly requestId: string }) => void;
    reject: (err: Error) => void;
    timer: ReturnType<typeof setTimeout>;
  }> = [];

  const flush = (): void => {
    while (cursor < completedIds.length && waiters.length > 0) {
      const waiter = waiters.shift();
      if (waiter === undefined) {
        break;
      }
      const requestId = completedIds[cursor++];
      clearTimeout(waiter.timer);
      waiter.resolve({ requestId });
    }
  };

  const onResponse = (response: Response): void => {
    let pathname: string;
    try {
      pathname = new URL(response.url()).pathname;
    } catch {
      return;
    }
    const method = response.request().method();
    const inputMatch = /^\/api\/render\/([^/]+)\/input$/.exec(pathname);
    if (inputMatch !== null && method === "GET") {
      inputStatusById.set(inputMatch[1], response.status());
      return;
    }
    const resultMatch = /^\/api\/render\/([^/]+)\/result$/.exec(pathname);
    if (resultMatch !== null && method === "POST") {
      const requestId = resultMatch[1];
      if (inputStatusById.get(requestId) === 200 && response.status() === 204) {
        completedIds.push(requestId);
        flush();
      }
    }
  };

  page.on("response", onResponse);

  return {
    waitForNextPair(
      timeoutMs = 15_000,
    ): Promise<{ readonly requestId: string }> {
      if (cursor < completedIds.length) {
        const requestId = completedIds[cursor++];
        return Promise.resolve({ requestId });
      }
      return new Promise((resolve, reject) => {
        const timer = setTimeout(() => {
          const idx = waiters.indexOf(entry);
          if (idx !== -1) {
            waiters.splice(idx, 1);
          }
          reject(
            new Error(
              `timed out waiting for live render input(200)/result(204) after ${timeoutMs}ms`,
            ),
          );
        }, timeoutMs);
        const entry = { resolve, reject, timer };
        waiters.push(entry);
      });
    },
    dispose(): void {
      page.off("response", onResponse);
      while (waiters.length > 0) {
        const waiter = waiters.shift();
        if (waiter === undefined) {
          break;
        }
        clearTimeout(waiter.timer);
        waiter.reject(new Error("live render traffic tracker disposed"));
      }
    },
  };
}

export async function captureLiveEditorBaseline(
  page: Page,
  run: (args: readonly string[], options?: RunOptions) => Promise<RunResult>,
  filePath: string,
  tracker: PutTracker,
  samplePoints: readonly Point[],
  latestDiskSnapshot?: DiskSnapshot,
): Promise<LiveEditorBaseline> {
  const diskBefore = latestDiskSnapshot ?? (await snapshotDisk(filePath));
  const putCountBefore = tracker.requests.length;
  const badge = page.getByTestId("sync-status-badge");
  await expect(badge).toHaveAttribute("data-status", /^(saved|connected)$/);
  const revision = (await badge.getAttribute("data-revision")) ?? "";
  expect(revision).not.toBe("");

  const canvasColors = await Promise.all(
    samplePoints.map((pt) => sampleStaticCanvasColor(page, pt.x, pt.y)),
  );
  const inspect = await runInspectJSON(run, ["--selected", filePath]);
  return {
    diskBefore,
    putCountBefore,
    samplePoints,
    canvasColors,
    revision,
    selectedElementIds: inspect.selection?.selectedElementIds ?? [],
    viewport: inspect.selection?.viewport ?? null,
  };
}

export async function assertLiveEditorUnchanged(
  page: Page,
  run: (args: readonly string[], options?: RunOptions) => Promise<RunResult>,
  filePath: string,
  tracker: PutTracker,
  baseline: LiveEditorBaseline,
  quietWindowMs = 650,
): Promise<void> {
  expect(tracker.requests).toHaveLength(baseline.putCountBefore);
  await assertNoUnexpectedWrites(
    page,
    filePath,
    tracker,
    baseline.diskBefore,
    quietWindowMs,
  );
  expect(tracker.requests).toHaveLength(baseline.putCountBefore);

  const badge = page.getByTestId("sync-status-badge");
  await expect(badge).toHaveAttribute("data-status", /^(saved|connected)$/);
  await expect(badge).toHaveAttribute("data-revision", baseline.revision);

  const canvasAfter = await Promise.all(
    baseline.samplePoints.map((pt) =>
      sampleStaticCanvasColor(page, pt.x, pt.y),
    ),
  );
  expect(canvasAfter).toEqual(baseline.canvasColors);

  const inspectAfter = await runInspectJSON(run, ["--selected", filePath]);
  expect(inspectAfter.selection?.selectedElementIds ?? []).toEqual(
    baseline.selectedElementIds,
  );
  expect(inspectAfter.selection?.viewport ?? null).toEqual(baseline.viewport);
}

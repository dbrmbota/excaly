import * as path from "node:path";
import type { APIResponse, Page, Route } from "@playwright/test";
import { expect, test } from "./fixtures";
import {
  assertNoUnexpectedWrites,
  drawRectangle,
  makeScene,
  readDiskScene,
  runInspectJSON,
  sampleStaticCanvasColor,
  snapshotDisk,
  trackPutRequests,
  waitForEditorReady,
} from "./helpers";
import {
  assertLiveEditorUnchanged,
  captureLiveEditorBaseline,
  createBrowserMarkerProbe,
  inspectPngOnBlankPage,
  REFERENCE_COLORS,
  runRenderJSON,
  trackLiveRenderTraffic,
} from "./render-helpers";
import { probeHealth } from "./workspace";

const AGENT_BG_COLOR = "#ffe3e3";
const AGENT_FILL_COLOR = REFERENCE_COLORS.blue;

async function countStaticCanvasDarkPixels(
  page: Page,
  rect: {
    readonly x: number;
    readonly y: number;
    readonly width: number;
    readonly height: number;
  },
): Promise<number> {
  return page.evaluate((r) => {
    const canvas = document.querySelector<HTMLCanvasElement>(
      "canvas.excalidraw__canvas.static",
    );
    if (canvas === null) {
      throw new Error("static canvas not found");
    }
    const ctx = canvas.getContext("2d");
    if (ctx === null) {
      throw new Error("static canvas context unavailable");
    }
    const dpr = window.devicePixelRatio || 1;
    const x0 = Math.max(0, Math.floor(r.x * dpr));
    const y0 = Math.max(0, Math.floor(r.y * dpr));
    const w = Math.max(1, Math.ceil(r.width * dpr));
    const h = Math.max(1, Math.ceil(r.height * dpr));
    const data = ctx.getImageData(x0, y0, w, h).data;
    let dark = 0;
    for (let i = 0; i < data.length; i += 4) {
      if (
        data[i + 3] >= 200 &&
        data[i] <= 80 &&
        data[i + 1] <= 80 &&
        data[i + 2] <= 80
      ) {
        dark++;
      }
    }
    return dark;
  }, rect);
}

interface FirstPutGate {
  waitForCommitted(timeoutMs?: number): Promise<void>;
  releaseAndDrain(): Promise<void>;
}

async function installFirstPutGate(page: Page): Promise<FirstPutGate> {
  let intercepted = false;
  let routeError: unknown = null;
  let released = false;
  let releaseResolve: (() => void) | null = null;
  const releasePromise = new Promise<void>((resolve) => {
    releaseResolve = resolve;
  });

  let committedResolve: (() => void) | null = null;
  let committedReject: ((err: Error) => void) | null = null;
  let committedSettled = false;
  const committedPromise = new Promise<void>((resolve, reject) => {
    committedResolve = resolve;
    committedReject = reject;
  });

  let handlerDoneResolve: (() => void) | null = null;
  const handlerDonePromise = new Promise<void>((resolve) => {
    handlerDoneResolve = resolve;
  });

  const routeHandler = async (route: Route): Promise<void> => {
    const request = route.request();
    let isFilePut = false;
    if (request.method() === "PUT") {
      try {
        isFilePut = new URL(request.url()).pathname === "/api/file";
      } catch {
        isFilePut = false;
      }
    }
    if (!isFilePut || intercepted) {
      await route.continue();
      return;
    }
    intercepted = true;
    let response: APIResponse | null = null;
    try {
      response = await route.fetch();
      if (response.status() !== 200) {
        throw new Error(`expected PUT /api/file 200, got ${response.status()}`);
      }
      if (!committedSettled) {
        committedSettled = true;
        committedResolve?.();
      }
      await releasePromise;
      await route.fulfill({ response });
    } catch (err: unknown) {
      routeError = err;
      if (!committedSettled) {
        committedSettled = true;
        committedReject?.(err instanceof Error ? err : new Error(String(err)));
      }
      if (response !== null) {
        await route.fulfill({ response }).catch(() => {});
      } else {
        await route.abort().catch(() => {});
      }
    } finally {
      handlerDoneResolve?.();
    }
  };

  await page.route("**/api/file", routeHandler);

  return {
    async waitForCommitted(timeoutMs = 10_000): Promise<void> {
      let timer: ReturnType<typeof setTimeout> | undefined;
      try {
        await Promise.race([
          committedPromise,
          new Promise<never>((_, reject) => {
            timer = setTimeout(
              () => reject(new Error("timed out waiting for gated PUT 200")),
              timeoutMs,
            );
          }),
        ]);
      } finally {
        if (timer !== undefined) {
          clearTimeout(timer);
        }
      }
      if (routeError !== null) {
        throw routeError;
      }
    },
    async releaseAndDrain(): Promise<void> {
      if (!released) {
        released = true;
        releaseResolve?.();
      }
      if (intercepted) {
        await Promise.race([
          handlerDonePromise,
          new Promise<void>((resolve) => setTimeout(resolve, 5_000)),
        ]);
      }
      await page.unroute("**/api/file", routeHandler);
      if (routeError !== null) {
        throw routeError;
      }
    },
  };
}

test("human save renders newly drawn element from disk without mutating editor or file", async ({
  browser,
  page,
  startExcaly,
}) => {
  const excaly = await startExcaly();
  const marker = await createBrowserMarkerProbe(excaly.tempDir);
  const tracker = trackPutRequests(page);
  const traffic = trackLiveRenderTraffic(page);

  try {
    await page.goto(excaly.authURL);
    await waitForEditorReady(page, "1");
    expect(tracker.requests).toHaveLength(0);

    await drawRectangle(page, { x: 220, y: 220 }, { x: 420, y: 360 });
    await expect.poll(() => tracker.responses.at(-1)?.status).toBe(200);
    expect(tracker.requests).toHaveLength(1);

    const badge = page.getByTestId("sync-status-badge");
    await expect
      .poll(async () => Number(await badge.getAttribute("data-revision")))
      .toBeGreaterThanOrEqual(2);
    await expect(badge).toHaveAttribute("data-status", /^(saved|connected)$/);

    const diskScene = await readDiskScene(excaly.filePath);
    const liveRects = diskScene.elements.filter(
      (e) => e.type === "rectangle" && !e.isDeleted,
    );
    expect(liveRects).toHaveLength(1);
    const rectId = liveRects[0].id;
    const intentionalDisk = await snapshotDisk(excaly.filePath);

    await expect
      .poll(async () => {
        const sel = await runInspectJSON(excaly.run, [
          "--selected",
          excaly.filePath,
        ]);
        return sel.selection?.selectedElementIds ?? [];
      })
      .toEqual([rectId]);

    const samplePoints = [
      { x: 220, y: 220 },
      { x: 320, y: 290 },
      { x: 640, y: 600 },
    ] as const;
    const baseline = await captureLiveEditorBaseline(
      page,
      excaly.run,
      excaly.filePath,
      tracker,
      samplePoints,
      intentionalDisk,
    );

    const cropPngPath = path.join(excaly.tempDir, "human-crop.png");
    const [report] = await Promise.all([
      runRenderJSON(
        excaly.run,
        [excaly.filePath, "--elements", rectId],
        cropPngPath,
        "png",
        { browserPath: marker.browserPath },
      ),
      traffic.waitForNextPair(),
    ]);
    await marker.assertNotLaunched();

    const cropPng = await inspectPngOnBlankPage(browser, cropPngPath);
    expect(cropPng.width).toBe(report.width);
    expect(cropPng.height).toBe(report.height);
    expect(cropPng.all.dark).toBeGreaterThan(100);
    expect(cropPng.corners.white).toBe(cropPng.corners.total);
    expect(cropPng.nonWhiteBounds).not.toBeNull();
    if (cropPng.nonWhiteBounds !== null) {
      const extentW = cropPng.nonWhiteBounds.maxX - cropPng.nonWhiteBounds.minX;
      const extentH = cropPng.nonWhiteBounds.maxY - cropPng.nonWhiteBounds.minY;
      expect(extentW).toBeGreaterThanOrEqual(180);
      expect(extentW).toBeLessThanOrEqual(225);
      expect(extentH).toBeGreaterThanOrEqual(120);
      expect(extentH).toBeLessThanOrEqual(165);
    }

    await assertLiveEditorUnchanged(
      page,
      excaly.run,
      excaly.filePath,
      tracker,
      baseline,
    );
  } finally {
    traffic.dispose();
    tracker.dispose();
  }
});

test("agent write renders fresh B from disk while editor holds in-flight PUT for A", async ({
  browser,
  page,
  startExcaly,
}) => {
  const excaly = await startExcaly({
    initialContent: makeScene({ elements: [], viewBackgroundColor: "#ffffff" }),
  });
  const marker = await createBrowserMarkerProbe(excaly.tempDir);
  const tracker = trackPutRequests(page);
  const traffic = trackLiveRenderTraffic(page);
  let gate: FirstPutGate | null = null;

  try {
    await page.goto(excaly.authURL);
    await waitForEditorReady(page, "1");

    gate = await installFirstPutGate(page);
    await drawRectangle(page, { x: 220, y: 220 }, { x: 420, y: 360 });
    await gate.waitForCommitted();

    const badge = page.getByTestId("sync-status-badge");
    await expect(badge).toHaveAttribute("data-status", "saving");
    await expect(badge).toHaveAttribute("data-revision", "1");
    expect(tracker.requests).toHaveLength(1);

    const sceneA = await readDiskScene(excaly.filePath);
    const liveA = sceneA.elements.filter((e) => !e.isDeleted);
    expect(liveA).toHaveLength(1);
    const elemA = liveA[0];

    expect(await sampleStaticCanvasColor(page, 640, 600)).toBe("#ffffff");
    expect(
      await countStaticCanvasDarkPixels(page, {
        x: 205,
        y: 205,
        width: 230,
        height: 170,
      }),
    ).toBeGreaterThan(20);

    let selBefore = await runInspectJSON(excaly.run, [
      "--selected",
      excaly.filePath,
    ]);
    await expect
      .poll(async () => {
        selBefore = await runInspectJSON(excaly.run, [
          "--selected",
          excaly.filePath,
        ]);
        return selBefore.selection?.selectedElementIds ?? [];
      })
      .toEqual([elemA.id]);
    const viewportBefore = selBefore.selection?.viewport ?? null;
    expect(viewportBefore).not.toBeNull();

    const sceneB = makeScene({
      viewBackgroundColor: AGENT_BG_COLOR,
      elements: [
        {
          ...elemA,
          fillStyle: "solid",
          roughness: 0,
          backgroundColor: AGENT_FILL_COLOR,
          strokeColor: AGENT_FILL_COLOR,
        },
      ],
    });

    const freshPngPath = path.join(excaly.tempDir, "fresh-b.png");
    const pairPromise = traffic.waitForNextPair();
    await excaly.writeDiskAtomic(sceneB);
    const diskB = await snapshotDisk(excaly.filePath);

    const [report] = await Promise.all([
      runRenderJSON(excaly.run, [excaly.filePath], freshPngPath, "png", {
        browserPath: marker.browserPath,
      }),
      pairPromise,
    ]);
    await marker.assertNotLaunched();

    const freshPng = await inspectPngOnBlankPage(
      browser,
      freshPngPath,
      [],
      [AGENT_BG_COLOR, AGENT_FILL_COLOR],
    );
    expect(freshPng.width).toBe(report.width);
    expect(freshPng.height).toBe(report.height);
    expect(freshPng.matchedCorners[AGENT_BG_COLOR]).toBe(
      freshPng.corners.total,
    );
    expect(freshPng.matchedAll[AGENT_FILL_COLOR]).toBeGreaterThan(10_000);
    expect(freshPng.all.white).toBe(0);

    await expect
      .poll(
        async () =>
          (await probeHealth(excaly.authURL, excaly.filePath)).revision,
      )
      .toBeGreaterThan(2);

    expect(await sampleStaticCanvasColor(page, 640, 600)).toBe("#ffffff");
    expect(await sampleStaticCanvasColor(page, 320, 290)).toBe("#ffffff");
    await expect(badge).toHaveAttribute("data-revision", "1");
    await expect(badge).toHaveAttribute("data-status", "saving");

    const selDuringHold = await runInspectJSON(excaly.run, [
      "--selected",
      excaly.filePath,
    ]);
    expect(selDuringHold.selection?.selectedElementIds ?? []).toEqual([
      elemA.id,
    ]);
    expect(selDuringHold.selection?.viewport ?? null).toEqual(viewportBefore);
    expect(tracker.requests).toHaveLength(1);
    expect(await snapshotDisk(excaly.filePath)).toEqual(diskB);

    await gate.releaseAndDrain();
    gate = null;

    await expect
      .poll(async () => Number(await badge.getAttribute("data-revision")))
      .toBeGreaterThanOrEqual(3);
    await expect(badge).toHaveAttribute("data-status", "connected");
    await expect
      .poll(() => sampleStaticCanvasColor(page, 640, 600))
      .toBe(AGENT_BG_COLOR);
    await expect
      .poll(() => sampleStaticCanvasColor(page, 320, 290))
      .toBe(AGENT_FILL_COLOR);

    await assertNoUnexpectedWrites(page, excaly.filePath, tracker, diskB, 650);
    expect(tracker.requests).toHaveLength(1);
  } finally {
    if (gate !== null) {
      await gate.releaseAndDrain();
    }
    traffic.dispose();
    tracker.dispose();
  }
});

import { readFile, writeFile } from "node:fs/promises";
import * as path from "node:path";
import { expect, test } from "./fixtures";
import {
  runInspectJSON,
  snapshotDisk,
  trackPutRequests,
  waitForEditorReady,
} from "./helpers";
import {
  assertLiveEditorUnchanged,
  buildReferenceScene,
  captureLiveEditorBaseline,
  createBrowserMarkerProbe,
  inspectPngOnBlankPage,
  inspectSvgOnBlankPage,
  runRenderJSON,
  trackLiveRenderTraffic,
} from "./render-helpers";

const SAMPLE_POINTS = [
  { x: 200, y: 190 },
  { x: 350, y: 155 },
  { x: 680, y: 510 },
  { x: 600, y: 150 },
] as const;

test("live render exports full PNG, scaled frame PNG, and transparent element SVG without mutation", async ({
  browser,
  page,
  startExcaly,
}) => {
  const excaly = await startExcaly({
    initialContent: buildReferenceScene(),
  });
  const marker = await createBrowserMarkerProbe(excaly.tempDir);
  const tracker = trackPutRequests(page);
  const traffic = trackLiveRenderTraffic(page);

  try {
    await page.goto(excaly.authURL);
    await waitForEditorReady(page, "1");

    await page
      .locator("canvas.excalidraw__canvas.interactive")
      .click({ position: { x: 200, y: 190 } });
    await expect
      .poll(async () => {
        const sel = await runInspectJSON(excaly.run, [
          "--selected",
          excaly.filePath,
        ]);
        return sel.selection?.selectedElementIds ?? [];
      })
      .toEqual(["red-block"]);

    const intentionalDisk = await snapshotDisk(excaly.filePath);

    const fullPngPath = path.join(excaly.tempDir, "full.png");
    const baseline1 = await captureLiveEditorBaseline(
      page,
      excaly.run,
      excaly.filePath,
      tracker,
      SAMPLE_POINTS,
      intentionalDisk,
    );
    const [fullReport] = await Promise.all([
      runRenderJSON(excaly.run, [excaly.filePath], fullPngPath, "png", {
        browserPath: marker.browserPath,
      }),
      traffic.waitForNextPair(),
    ]);
    await marker.assertNotLaunched();
    const fullPng = await inspectPngOnBlankPage(browser, fullPngPath);
    expect(fullPng.width).toBe(fullReport.width);
    expect(fullPng.height).toBe(fullReport.height);
    expect(fullPng.all.red).toBeGreaterThan(1_000);
    expect(fullPng.all.blue).toBeGreaterThan(1_000);
    expect(fullPng.all.green).toBeGreaterThan(1_000);
    expect(fullPng.corners.white).toBe(fullPng.corners.total);
    await assertLiveEditorUnchanged(
      page,
      excaly.run,
      excaly.filePath,
      tracker,
      baseline1,
    );

    const framePngPath = path.join(excaly.tempDir, "arch-2x.png");
    const baseline2 = await captureLiveEditorBaseline(
      page,
      excaly.run,
      excaly.filePath,
      tracker,
      SAMPLE_POINTS,
      intentionalDisk,
    );
    const [frameReport] = await Promise.all([
      runRenderJSON(
        excaly.run,
        [excaly.filePath, "--frame", "Arch", "--scale", "2"],
        framePngPath,
        "png",
        { browserPath: marker.browserPath },
      ),
      traffic.waitForNextPair(),
    ]);
    await marker.assertNotLaunched();
    expect(frameReport.width).toBe(800);
    expect(frameReport.height).toBe(600);
    const framePng = await inspectPngOnBlankPage(browser, framePngPath, [
      { x: 100, y: 100, width: 200, height: 160 },
      { x: 380, y: 95, width: 240, height: 40 },
      { x: 680, y: 460, width: 100, height: 120 },
    ]);
    expect(framePng.width).toBe(800);
    expect(framePng.height).toBe(600);
    expect(framePng.all.green).toBe(0);
    expect(framePng.regions[0].red / framePng.regions[0].total).toBeGreaterThan(
      0.95,
    );
    expect(
      framePng.regions[1].blue / framePng.regions[1].total,
    ).toBeGreaterThan(0.95);
    expect(
      framePng.regions[2].white / framePng.regions[2].total,
    ).toBeGreaterThan(0.95);
    await assertLiveEditorUnchanged(
      page,
      excaly.run,
      excaly.filePath,
      tracker,
      baseline2,
    );

    const boxSvgPath = path.join(excaly.tempDir, "box.svg");
    const baseline3 = await captureLiveEditorBaseline(
      page,
      excaly.run,
      excaly.filePath,
      tracker,
      SAMPLE_POINTS,
      intentionalDisk,
    );
    const [svgReport] = await Promise.all([
      runRenderJSON(
        excaly.run,
        [excaly.filePath, "--elements", "box", "--background", "transparent"],
        boxSvgPath,
        "svg",
        { browserPath: marker.browserPath },
      ),
      traffic.waitForNextPair(),
    ]);
    await marker.assertNotLaunched();
    const boxSvg = await inspectSvgOnBlankPage(browser, boxSvgPath);
    expect(boxSvg.width).toBe(svgReport.width);
    expect(boxSvg.height).toBe(svgReport.height);
    expect(boxSvg.textContent).toContain("Hi");
    expect(boxSvg.all.blue).toBeGreaterThan(1_000);
    expect(boxSvg.all.red).toBe(0);
    expect(boxSvg.all.green).toBe(0);
    expect(boxSvg.corners.transparent).toBe(boxSvg.corners.total);
    await assertLiveEditorUnchanged(
      page,
      excaly.run,
      excaly.filePath,
      tracker,
      baseline3,
    );
  } finally {
    traffic.dispose();
    tracker.dispose();
  }
});

test("live render with missing element ID fails via live tab without fallback or mutating files", async ({
  page,
  startExcaly,
}) => {
  const excaly = await startExcaly({
    initialContent: buildReferenceScene(),
  });
  const marker = await createBrowserMarkerProbe(excaly.tempDir);
  const tracker = trackPutRequests(page);
  const traffic = trackLiveRenderTraffic(page);

  try {
    const outPath = path.join(excaly.tempDir, "existing.png");
    const sentinel = Buffer.from("EXISTING_PNG_SENTINEL");
    await writeFile(outPath, sentinel);

    await page.goto(excaly.authURL);
    await waitForEditorReady(page, "1");

    await page
      .locator("canvas.excalidraw__canvas.interactive")
      .click({ position: { x: 200, y: 190 } });
    await expect
      .poll(async () => {
        const sel = await runInspectJSON(excaly.run, [
          "--selected",
          excaly.filePath,
        ]);
        return sel.selection?.selectedElementIds ?? [];
      })
      .toEqual(["red-block"]);

    const baseline = await captureLiveEditorBaseline(
      page,
      excaly.run,
      excaly.filePath,
      tracker,
      SAMPLE_POINTS,
    );

    const [res] = await Promise.all([
      excaly.run(
        [
          "render",
          excaly.filePath,
          "--elements",
          "missing-element-id",
          "-o",
          outPath,
          "--json",
        ],
        { browserPath: marker.browserPath },
      ),
      traffic.waitForNextPair(),
    ]);

    expect(res.code).toBe(1);
    expect(res.stdout).toBe("");
    expect(res.stderr).toContain("missing-element-id");
    await marker.assertNotLaunched();
    expect((await readFile(outPath)).equals(sentinel)).toBe(true);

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

import { expect, test } from "./fixtures";
import {
  expectFiniteViewport,
  makeFreedrawElement,
  makeRectangleElement,
  makeScene,
  PROMPT_INJECTION_NOTICE,
  runInspectJSON,
  snapshotDisk,
  trackPutRequests,
  waitForEditorReady,
} from "./helpers";
import { probeHealth } from "./workspace";

function buildInspectionScene(): string {
  return makeScene({
    elements: [
      makeRectangleElement("target", {
        x: 200,
        y: 200,
        width: 160,
        height: 120,
        backgroundColor: "#a5d8ff",
        fillStyle: "solid",
        index: "a0",
      }),
      makeRectangleElement("neighbor", {
        x: 400,
        y: 200,
        width: 140,
        height: 120,
        backgroundColor: "#d3f9d8",
        fillStyle: "solid",
        index: "a1",
      }),
      makeRectangleElement("decoy", {
        x: 520,
        y: 200,
        width: 140,
        height: 120,
        backgroundColor: "#ffe3e3",
        fillStyle: "solid",
        index: "a2",
      }),
      makeFreedrawElement(
        "stroke",
        [
          [0, 0],
          [35, 10],
          [60, 20],
        ],
        {
          x: 320,
          y: 240,
          index: "a3",
        },
      ),
    ],
  });
}

test("inspect offline reports prompt-injection notice and freehand proximity", async ({
  createWorkspace,
}) => {
  const ws = await createWorkspace({ initialContent: buildInspectionScene() });

  const summary = await runInspectJSON(ws.run, [ws.filePath]);
  expect(summary.notice).toBe(PROMPT_INJECTION_NOTICE);
  expect(summary.counts).toEqual({
    frames: 0,
    nodes: 3,
    edges: 0,
    freehand: 1,
  });
  expect(summary.selection).toBeUndefined();
  expect(summary.freehand).toHaveLength(1);

  const stroke = summary.freehand[0];
  expect(stroke.id).toBe("stroke");
  expect(stroke.overlaps).toEqual(["target"]);
  expect(stroke.nearby).toHaveLength(1);
  expect(stroke.nearby[0].id).toBe("neighbor");
  expect(stroke.nearby[0].distance).toBeGreaterThan(0);
  expect(stroke.overlaps).not.toContain("decoy");
  expect(stroke.nearby.some((n) => n.id === "decoy")).toBe(false);
});

test("inspect --selected tracks browser selection, clears on empty-canvas click, and fails with zero tabs", async ({
  page,
  startExcaly,
}) => {
  const excaly = await startExcaly({
    initialContent: buildInspectionScene(),
  });
  const tracker = trackPutRequests(page);
  try {
    await page.goto(excaly.authURL);
    await waitForEditorReady(page, "1");
    const diskBefore = await snapshotDisk(excaly.filePath);

    await page
      .locator("canvas.excalidraw__canvas.interactive")
      .click({ position: { x: 250, y: 260 } });

    let selectedSummary = await runInspectJSON(excaly.run, [
      "--selected",
      excaly.filePath,
    ]);
    await expect
      .poll(async () => {
        selectedSummary = await runInspectJSON(excaly.run, [
          "--selected",
          excaly.filePath,
        ]);
        return selectedSummary.selection?.selectedElementIds ?? [];
      })
      .toEqual(["target"]);

    expect(selectedSummary.notice).toBe(PROMPT_INJECTION_NOTICE);
    expect(selectedSummary.selection?.unresolvedIds).toEqual([]);
    expectFiniteViewport(selectedSummary.selection?.viewport);
    expect(selectedSummary.nodes.map((n) => n.id)).toEqual(["target"]);
    expect(selectedSummary.freehand.map((f) => f.id)).toEqual(["stroke"]);
    expect(selectedSummary.freehand[0].overlaps).toEqual(["target"]);

    await page
      .locator("canvas.excalidraw__canvas.interactive")
      .click({ position: { x: 640, y: 650 } });

    let clearedSummary = selectedSummary;
    await expect
      .poll(async () => {
        clearedSummary = await runInspectJSON(excaly.run, [
          "--selected",
          excaly.filePath,
        ]);
        return clearedSummary.selection?.selectedElementIds ?? ["pending"];
      })
      .toEqual([]);

    expect(clearedSummary.selection?.unresolvedIds).toEqual([]);
    expectFiniteViewport(clearedSummary.selection?.viewport);
    expect(clearedSummary.counts).toEqual({
      frames: 0,
      nodes: 0,
      edges: 0,
      freehand: 0,
    });
    expect(clearedSummary.frames).toEqual([]);
    expect(clearedSummary.nodes).toEqual([]);
    expect(clearedSummary.edges).toEqual([]);
    expect(clearedSummary.freehand).toEqual([]);

    expect(tracker.requests).toHaveLength(0);
    const diskAfter = await snapshotDisk(excaly.filePath);
    expect(diskAfter).toEqual(diskBefore);

    await page.close();
    await expect
      .poll(
        async () => (await probeHealth(excaly.authURL, excaly.filePath)).tabs,
      )
      .toBe(0);

    const noTabRes = await excaly.run([
      "inspect",
      "--selected",
      "--json",
      excaly.filePath,
    ]);
    expect(noTabRes.code).toBe(1);
    expect(noTabRes.stdout).toBe("");
    expect(noTabRes.stderr).toContain("no open browser tab");
  } finally {
    tracker.dispose();
  }
});

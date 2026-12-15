import { writeFile } from "node:fs/promises";
import * as path from "node:path";
import { expect, test } from "./fixtures";
import {
  expectFiniteViewport,
  type InspectSummary,
  makeFreedrawElement,
  makeRectangleElement,
  makeScene,
  makeTextElement,
  PROMPT_INJECTION_NOTICE,
  runInspectJSON,
  snapshotDisk,
  trackPutRequests,
  waitForEditorReady,
} from "./helpers";
import { validateJSONContract } from "./json-contracts";
import { canonicalPath, probeHealth } from "./workspace";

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

function buildFrameEdgeScene(): string {
  const labelId = "orders-label";
  return makeScene({
    elements: [
      makeRectangleElement("orders-frame", {
        type: "frame",
        name: "Orders",
        x: 80,
        y: 80,
        width: 500,
        height: 320,
        index: "a0",
      }),
      makeRectangleElement("orders-box", {
        x: 140,
        y: 160,
        width: 200,
        height: 120,
        frameId: "orders-frame",
        boundElements: [{ id: labelId, type: "text" }],
        index: "a1",
      }),
      makeTextElement(labelId, "API", {
        x: 220,
        y: 208,
        width: 40,
        height: 25,
        containerId: "orders-box",
        frameId: "orders-frame",
        index: "a2",
      }),
      makeRectangleElement("queue", {
        x: 380,
        y: 160,
        width: 140,
        height: 120,
        frameId: "orders-frame",
        index: "a3",
      }),
      makeRectangleElement("orders-arrow", {
        type: "arrow",
        x: 340,
        y: 220,
        width: 40,
        height: 0,
        points: [
          [0, 0],
          [40, 0],
        ],
        startBinding: { elementId: "orders-box" },
        endBinding: { elementId: "queue" },
        frameId: "orders-frame",
        index: "a4",
      }),
      makeRectangleElement("outside-box", {
        x: 700,
        y: 160,
        width: 100,
        height: 100,
        index: "a5",
      }),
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

test("inspect reports frame-filtered nodes, edges and projected notes", async ({
  createWorkspace,
}) => {
  const ws = await createWorkspace({
    initialContent: buildFrameEdgeScene(),
  });
  const notesFile = path.join(ws.tempDir, "notes.json");
  await writeFile(
    notesFile,
    JSON.stringify({
      version: 1,
      filePath: await canonicalPath(ws.filePath),
      notes: [
        {
          id: "note-1",
          elementIds: ["orders-box", "outside-box", "missing-target"],
          body: "Rename API to Orders API",
          createdAt: "2026-01-02T03:04:05Z",
        },
      ],
    }),
    "utf8",
  );

  const summary = await runInspectJSON(ws.run, [
    "--frame",
    "Orders",
    "--notes-file",
    notesFile,
    ws.filePath,
  ]);
  expect(summary.frameFilter).toBe("Orders");
  expect(summary.counts).toEqual({
    frames: 1,
    nodes: 2,
    edges: 1,
    freehand: 0,
  });
  expect(summary.frames).toHaveLength(1);
  expect(summary.frames[0].name).toBe("Orders");
  expect(summary.nodes.map((node) => node.id)).toEqual(["orders-box", "queue"]);
  expect(summary.nodes[0].label).toBe("API");
  expect(summary.edges).toHaveLength(1);
  expect(summary.edges[0]).toMatchObject({
    id: "orders-arrow",
    from: "orders-box",
    to: "queue",
  });
  expect(summary.notes).toEqual([
    {
      id: "note-1",
      elementIds: ["orders-box", "outside-box", "missing-target"],
      body: "Rename API to Orders API",
      createdAt: "2026-01-02T03:04:05Z",
      targets: [
        { id: "orders-box", type: "rectangle", label: "API" },
        { id: "outside-box", type: "rectangle" },
      ],
      unresolvedIds: ["missing-target"],
      excludedIds: ["outside-box"],
    },
  ]);
});

test("inspect warns and returns notesError instead of notes for a corrupt notes file", async ({
  createWorkspace,
}) => {
  const ws = await createWorkspace({ initialContent: buildInspectionScene() });
  const notesFile = path.join(ws.tempDir, "corrupt-notes.json");
  await writeFile(notesFile, "{invalid", "utf8");

  const res = await ws.run([
    "inspect",
    ws.filePath,
    "--json",
    "--notes-file",
    notesFile,
  ]);
  expect(res.code).toBe(0);
  expect(res.stderr).toContain("warning: notes unavailable");
  const parsed: unknown = JSON.parse(res.stdout);
  validateJSONContract(
    "inspect",
    parsed,
    "excaly inspect --json (corrupt notes)",
  );
  const summary = parsed as InspectSummary;
  expect(summary.notesError).toBe("notes unavailable");
  expect(summary).not.toHaveProperty("notes");
});

test("inspect JSON contract rejects invalid notes combinations and nested mutations", async ({
  createWorkspace,
}) => {
  const ws = await createWorkspace({ initialContent: buildInspectionScene() });
  const base = await runInspectJSON(ws.run, [ws.filePath]);

  const both = structuredClone(base) as unknown as Record<string, unknown>;
  both.notesError = "notes unavailable";
  expect(() =>
    validateJSONContract("inspect", both, "excaly inspect --json"),
  ).toThrow(/\/ \(oneOf\)/);

  const neither = structuredClone(base) as unknown as Record<string, unknown>;
  delete neither.notes;
  expect(() =>
    validateJSONContract("inspect", neither, "excaly inspect --json"),
  ).toThrow(/\/ \(oneOf\)/);

  const unexpected = structuredClone(base) as unknown as {
    nodes: Array<Record<string, unknown>>;
  };
  unexpected.nodes[0].extra = true;
  expect(() =>
    validateJSONContract("inspect", unexpected, "excaly inspect --json"),
  ).toThrow(/\/nodes\/0\/extra \(additionalProperties\)/);

  const wrongType = structuredClone(base) as unknown as {
    counts: Record<string, unknown>;
  };
  wrongType.counts.nodes = "3";
  expect(() =>
    validateJSONContract("inspect", wrongType, "excaly inspect --json"),
  ).toThrow(/\/counts\/nodes \(type\)/);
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

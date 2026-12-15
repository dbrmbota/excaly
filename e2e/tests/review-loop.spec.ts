import { readFile } from "node:fs/promises";
import type { Page } from "@playwright/test";
import { expect, test } from "./fixtures";
import {
  drawRectangle,
  makeRectangleElement,
  makeScene,
  makeTextElement,
  PROMPT_INJECTION_NOTICE,
  readDiskScene,
  readLiveSceneElements,
  runInspectJSON,
  snapshotDisk,
  trackPutRequests,
  waitForEditorReady,
} from "./helpers";
import {
  addNote,
  assertReviewBaselineUnchanged,
  captureReviewBaseline,
  closeNotesSidebar,
  deleteNoteConfirmed,
  expectNotesCount,
  listNotes,
  noteCard,
  noteTargetChip,
  openNotesSidebar,
  type ReviewFixture,
  startWait,
  submitAndReceive,
} from "./review-helpers";

const BOX_ID = "orders-box";
const LABEL_ID = "orders-label";
const RENAME_NOTE_BODY = "Rename the label to Orders API";
const FIRST_COMMENT = "Rename API to Orders API and keep the new rectangle";
const ORDERS_LABEL = "Orders API";

function buildLoopScene(): string {
  return makeScene({
    elements: [
      makeRectangleElement(BOX_ID, {
        x: 160,
        y: 140,
        width: 260,
        height: 160,
        backgroundColor: "#a5d8ff",
        strokeColor: "#1971c2",
        fillStyle: "solid",
        roughness: 0,
        roundness: null,
        index: "a0",
        boundElements: [{ id: LABEL_ID, type: "text" }],
      }),
      makeTextElement(LABEL_ID, "API", {
        x: 270,
        y: 208,
        width: 40,
        height: 25,
        fontSize: 20,
        textAlign: "center",
        verticalAlign: "middle",
        containerId: BOX_ID,
        roughness: 0,
        roundness: null,
        index: "a1",
      }),
    ],
  });
}

async function selectBox(page: Page, excaly: ReviewFixture): Promise<void> {
  await page
    .locator("canvas.excalidraw__canvas.interactive")
    .click({ position: { x: 200, y: 180 } });
  await expect
    .poll(async () => {
      const selection = await runInspectJSON(excaly.run, [
        "--selected",
        excaly.filePath,
      ]);
      return selection.selection?.selectedElementIds ?? [];
    })
    .toEqual([BOX_ID]);
}

test("two-round review loop: rename note, reviewer edit, agent fix, deletion, approval", async ({
  page,
  startExcaly,
}) => {
  const excaly = await startExcaly({ initialContent: buildLoopScene() });
  const tracker = trackPutRequests(page);
  let navigationCount = 0;
  const onFrameNavigated = (): void => {
    navigationCount += 1;
  };
  try {
    await page.goto(excaly.authURL);
    await waitForEditorReady(page, "1");
    await expectNotesCount(page, 0);
    page.on("framenavigated", onFrameNavigated);

    const initialBaseline = await captureReviewBaseline(
      page,
      excaly.filePath,
      tracker,
    );
    await selectBox(page, excaly);

    const renameNote = await addNote(page, excaly, RENAME_NOTE_BODY);
    expect(renameNote.elementIds).toEqual([BOX_ID]);
    const renameCard = noteCard(page, renameNote.id);
    await expect(renameCard).toBeVisible();
    const initialChip = noteTargetChip(renameCard, BOX_ID);
    await expect(initialChip).toHaveAttribute("data-missing", "false");
    await expect(initialChip).toHaveAttribute("title", "API (orders-box)");
    await assertReviewBaselineUnchanged(
      page,
      excaly.filePath,
      tracker,
      initialBaseline,
    );

    const putResponsesBeforeDraw = tracker.responses.length;
    await drawRectangle(page, { x: 600, y: 220 }, { x: 800, y: 360 });
    await expect
      .poll(() =>
        tracker.responses
          .slice(putResponsesBeforeDraw)
          .some((response) => response.status === 200),
      )
      .toBe(true);

    const badge = page.getByTestId("sync-status-badge");
    await expect
      .poll(async () => Number(await badge.getAttribute("data-revision")))
      .toBeGreaterThan(Number(initialBaseline.revision));
    await expect(badge).toHaveAttribute("data-status", /^(saved|connected)$/);

    const findUserRectangle = async () => {
      const scene = await readDiskScene(excaly.filePath);
      return scene.elements.filter(
        (element) =>
          element.type === "rectangle" &&
          !element.isDeleted &&
          element.id !== BOX_ID,
      );
    };
    await expect.poll(async () => (await findUserRectangle()).length).toBe(1);
    const [userRectangle] = await findUserRectangle();
    if (userRectangle === undefined) {
      throw new Error("drawn rectangle missing from saved scene");
    }
    const userGeometry = {
      x: userRectangle.x,
      y: userRectangle.y,
      width: userRectangle.width,
      height: userRectangle.height,
    };
    const drawBaseline = await captureReviewBaseline(
      page,
      excaly.filePath,
      tracker,
    );
    expect(Number(drawBaseline.revision)).toBeGreaterThan(
      Number(initialBaseline.revision),
    );

    const wait1 = startWait(excaly);
    await page.getByTestId("notes-done-reviewing-button").click();
    const firstVerdictSelect = page.getByTestId("verdict-select");
    await expect(firstVerdictSelect).toBeVisible();
    await firstVerdictSelect.selectOption("changes_requested");
    await page.getByTestId("verdict-global-note").fill(FIRST_COMMENT);

    const firstRound = await submitAndReceive(page, excaly, wait1, {
      verdict: "changes_requested",
      globalNote: FIRST_COMMENT,
    });
    const firstResult = firstRound.result;
    expect(firstResult.notice).toBe(PROMPT_INJECTION_NOTICE);
    expect(firstResult.file).toBe(excaly.filePath);
    expect(firstResult.verdict).toBe("changes_requested");
    expect(firstResult.globalNote).toBe(FIRST_COMMENT);
    expect(firstResult.revision).toBe(Number(drawBaseline.revision));
    expect(firstResult.notes).toEqual([renameNote]);
    expect(firstResult.elements).toEqual([
      { id: BOX_ID, type: "rectangle", label: "API" },
    ]);
    expect(firstResult.elements.map((element) => element.id)).not.toContain(
      userRectangle.id,
    );
    expect(firstResult.unresolvedIds).toEqual([]);
    expect(firstResult.contextError).toBeUndefined();

    const inspectedBefore = await runInspectJSON(excaly.run, [excaly.filePath]);
    expect(inspectedBefore.notice).toBe(PROMPT_INJECTION_NOTICE);
    expect(inspectedBefore.file).toBe(excaly.filePath);
    expect(inspectedBefore.notesError).toBeUndefined();
    expect(inspectedBefore.notes ?? []).toHaveLength(1);
    const [inspectedNote] = inspectedBefore.notes ?? [];
    if (inspectedNote === undefined) {
      throw new Error("note missing from inspect summary");
    }
    expect(inspectedNote.id).toBe(renameNote.id);
    expect(inspectedNote.elementIds).toEqual([BOX_ID]);
    expect(inspectedNote.body).toBe(RENAME_NOTE_BODY);
    expect(inspectedNote.createdAt).toBe(renameNote.createdAt);
    expect(inspectedNote.targets).toEqual([
      { id: BOX_ID, type: "rectangle", label: "API" },
    ]);
    const inspectedUserRect = inspectedBefore.nodes.find(
      (node) => node.id === userRectangle.id,
    );
    if (inspectedUserRect === undefined) {
      throw new Error("drawn rectangle missing from inspect nodes");
    }
    expect(inspectedUserRect.type).toBe("rectangle");
    expect(inspectedUserRect.bounds).toEqual({
      x: Math.round(userGeometry.x),
      y: Math.round(userGeometry.y),
      width: Math.round(userGeometry.width),
      height: Math.round(userGeometry.height),
    });
    await assertReviewBaselineUnchanged(
      page,
      excaly.filePath,
      tracker,
      drawBaseline,
    );
    expect(navigationCount).toBe(0);

    const latestRaw = await readFile(excaly.filePath, "utf8");
    const latestScene = JSON.parse(latestRaw) as {
      readonly elements: Array<Record<string, unknown>>;
      readonly [key: string]: unknown;
    };
    const labelIndex = latestScene.elements.findIndex(
      (element) => element.id === LABEL_ID,
    );
    if (labelIndex === -1) {
      throw new Error("bound label missing from saved scene");
    }
    const labelElement = latestScene.elements[labelIndex];
    if (labelElement === undefined) {
      throw new Error("bound label element is undefined");
    }
    const labelVersion =
      typeof labelElement.version === "number" ? labelElement.version : 0;
    const labelNonce =
      typeof labelElement.versionNonce === "number"
        ? labelElement.versionNonce
        : 0;
    const updatedLabel: Record<string, unknown> = {
      ...labelElement,
      text: ORDERS_LABEL,
      rawText: ORDERS_LABEL,
      originalText: ORDERS_LABEL,
      version: labelVersion + 1,
      versionNonce: labelNonce + 1,
    };
    const intendedScene = {
      ...latestScene,
      elements: latestScene.elements.map((element, index) =>
        index === labelIndex ? updatedLabel : element,
      ),
    };
    const intendedContent = JSON.stringify(intendedScene, null, 2);

    const putCountBeforeAgentEdit = tracker.requests.length;
    const wait2 = startWait(excaly);
    await excaly.writeDiskAtomic(intendedContent);
    const agentDisk = await snapshotDisk(excaly.filePath);
    expect(agentDisk.content).toBe(intendedContent);

    const drawRevision = Number(drawBaseline.revision);
    await expect
      .poll(async () => Number(await badge.getAttribute("data-revision")))
      .toBeGreaterThan(drawRevision);
    await expect(badge).toHaveAttribute("data-status", /^(saved|connected)$/);
    const agentBaseline = await captureReviewBaseline(
      page,
      excaly.filePath,
      tracker,
    );
    expect(agentBaseline.disk).toEqual(agentDisk);
    expect(agentBaseline.putCount).toBe(putCountBeforeAgentEdit);
    expect(Number(agentBaseline.revision)).toBeGreaterThan(drawRevision);
    expect(tracker.requests).toHaveLength(putCountBeforeAgentEdit);
    expect(await snapshotDisk(excaly.filePath)).toEqual(agentDisk);
    expect(navigationCount).toBe(0);

    const renamedChip = noteTargetChip(noteCard(page, renameNote.id), BOX_ID);
    await expect(renamedChip).toHaveAttribute(
      "title",
      "Orders API (orders-box)",
    );
    await expect(renamedChip).toContainText(ORDERS_LABEL);
    expect(await listNotes(excaly)).toEqual([renameNote]);
    await assertReviewBaselineUnchanged(
      page,
      excaly.filePath,
      tracker,
      agentBaseline,
    );

    await closeNotesSidebar(page);
    const liveElements = (await readLiveSceneElements(page)).filter(
      (element) => !element.isDeleted,
    );
    const liveById = new Map(
      liveElements.map((element) => [element.id, element]),
    );
    const liveBox = liveById.get(BOX_ID);
    const liveLabel = liveById.get(LABEL_ID);
    const liveUserRect = liveById.get(userRectangle.id);
    if (
      liveBox === undefined ||
      liveLabel === undefined ||
      liveUserRect === undefined
    ) {
      throw new Error("expected box, label and user rectangle in live scene");
    }
    expect(liveBox.type).toBe("rectangle");
    expect(liveBox.boundElements).toEqual([{ id: LABEL_ID, type: "text" }]);
    expect(liveLabel.type).toBe("text");
    expect(liveLabel.text).toBe(ORDERS_LABEL);
    expect(liveLabel.originalText).toBe(ORDERS_LABEL);
    expect(liveLabel.containerId).toBe(BOX_ID);
    expect(liveUserRect.type).toBe("rectangle");
    expect({
      x: liveUserRect.x,
      y: liveUserRect.y,
      width: liveUserRect.width,
      height: liveUserRect.height,
    }).toEqual(userGeometry);

    await openNotesSidebar(page);
    await expectNotesCount(page, 1);
    await deleteNoteConfirmed(page, excaly, renameNote);
    await expect(page.getByTestId("note-card")).toHaveCount(0);
    await expect(page.getByTestId("notes-empty")).toBeVisible();
    await expect(page.getByTestId("notes-sidebar-count")).toHaveText("0");
    await expectNotesCount(page, 0);
    expect(await listNotes(excaly)).toEqual([]);

    await page.getByTestId("notes-done-reviewing-button").click();
    const secondVerdictSelect = page.getByTestId("verdict-select");
    await expect(secondVerdictSelect).toBeVisible();
    await secondVerdictSelect.selectOption("approved");
    const globalNote = page.getByTestId("verdict-global-note");
    await expect(globalNote).toHaveValue("");

    const secondRound = await submitAndReceive(page, excaly, wait2, {
      verdict: "approved",
      globalNote: "",
    });
    const secondResult = secondRound.result;
    expect(secondResult.notice).toBe(PROMPT_INJECTION_NOTICE);
    expect(secondResult.file).toBe(excaly.filePath);
    expect(secondResult.verdict).toBe("approved");
    expect(secondResult.globalNote).toBe("");
    expect(secondResult.revision).toBe(Number(agentBaseline.revision));
    expect(secondResult.notes).toEqual([]);
    expect(secondResult.elements).toEqual([]);
    expect(secondResult.unresolvedIds).toEqual([]);
    expect(secondResult.contextError).toBeUndefined();

    await expect(page.getByTestId("notes-mutation-notice")).toHaveText(
      "Review delivered to waiting agent.",
    );
    expect(await listNotes(excaly)).toEqual([]);
    expect(navigationCount).toBe(0);
    await assertReviewBaselineUnchanged(
      page,
      excaly.filePath,
      tracker,
      agentBaseline,
    );
  } finally {
    page.off("framenavigated", onFrameNavigated);
    tracker.dispose();
  }
});

import type { Page } from "@playwright/test";
import { expect, test } from "./fixtures";
import {
  drawRectangle,
  expectFiniteViewport,
  makeRectangleElement,
  makeScene,
  PROMPT_INJECTION_NOTICE,
  readDiskScene,
  runInspectJSON,
  snapshotDisk,
  trackPutRequests,
  waitForEditorReady,
} from "./helpers";
import { validateJSONContract } from "./json-contracts";
import {
  addNote,
  assertReviewBaselineUnchanged,
  captureReviewBaseline,
  deleteNoteConfirmed,
  expectNotesCount,
  listNotes,
  noteCard,
  noteTargetChip,
  openNotesSidebar,
  type ReviewNote,
} from "./review-helpers";
import { isSameSessionIdentity } from "./workspace";

const NOTE_BODY = "Verify the API box";
const DECOY_ID = "visible-decoy";
const TARGET_ID = "far-target";
const FOCUS_NOTE_BODY = "Focus the distant box";
const SECOND_NOTE_BODY = "Check the second review note";

function buildScene(): string {
  return makeScene({
    elements: [
      makeRectangleElement("api-box", {
        x: 200,
        y: 200,
        width: 180,
        height: 120,
        backgroundColor: "#a5d8ff",
        strokeColor: "#1971c2",
        fillStyle: "solid",
        index: "a0",
      }),
    ],
  });
}

function buildFocusScene(): string {
  return makeScene({
    elements: [
      makeRectangleElement(DECOY_ID, {
        x: 140,
        y: 140,
        width: 150,
        height: 110,
        backgroundColor: "#d3f9d8",
        fillStyle: "solid",
        index: "a0",
      }),
      makeRectangleElement(TARGET_ID, {
        x: 5_000,
        y: 4_000,
        width: 140,
        height: 100,
        backgroundColor: "#ffe3e3",
        fillStyle: "solid",
        index: "a1",
      }),
    ],
  });
}

async function expectSavedNoteCard(page: Page, note: ReviewNote) {
  const card = noteCard(page, note.id);
  await expect(card).toBeVisible();
  await expect(card).toContainText(note.body);
  await expect(card.getByTestId("note-target-chip")).toHaveCount(
    note.elementIds.length,
  );
  for (const elementId of note.elementIds) {
    const chip = noteTargetChip(card, elementId);
    await expect(chip).toBeVisible();
    await expect(chip).toHaveAttribute("data-missing", "false");
    await expect(chip).toContainText(elementId);
  }
}

interface EventStreamMessage {
  readonly requestId: string;
  readonly eventName: string;
  readonly data: string;
}

interface EventStreamObserver {
  requestIds(): readonly string[];
  allMessages(): readonly EventStreamMessage[];
  cursor(): number;
  hasNoteAfter(cursor: number, noteId: string): boolean;
  hasEmptyNotesAfter(cursor: number): boolean;
  detach(): Promise<void>;
}

async function observeEventStream(page: Page): Promise<EventStreamObserver> {
  const cdp = await page.context().newCDPSession(page);
  await cdp.send("Network.enable");
  const requestIds: string[] = [];
  const messages: EventStreamMessage[] = [];
  cdp.on("Network.requestWillBeSent", (event) => {
    let pathname: string;
    try {
      pathname = new URL(event.request.url).pathname;
    } catch {
      return;
    }
    if (pathname === "/api/events") {
      requestIds.push(event.requestId);
    }
  });
  cdp.on("Network.eventSourceMessageReceived", (event) => {
    messages.push({
      requestId: event.requestId,
      eventName: event.eventName,
      data: event.data,
    });
  });
  const connectionMessages = (): EventStreamMessage[] => {
    const requestId = requestIds[0];
    if (requestId === undefined) {
      return [];
    }
    return messages.filter((message) => message.requestId === requestId);
  };
  const notesFramesAfter = (position: number): ReviewNote[][] => {
    const frames: ReviewNote[][] = [];
    for (const message of connectionMessages().slice(position)) {
      if (message.eventName !== "notes") {
        continue;
      }
      try {
        const parsed = JSON.parse(message.data) as { notes?: unknown };
        if (Array.isArray(parsed.notes)) {
          frames.push(parsed.notes as ReviewNote[]);
        }
      } catch {
        // A valid notes frame is required by the caller's assertion.
      }
    }
    return frames;
  };
  return {
    requestIds: () => requestIds,
    allMessages: () => messages,
    cursor: () => connectionMessages().length,
    hasNoteAfter: (position, noteId) =>
      notesFramesAfter(position).some((notes) =>
        notes.some((note) => note.id === noteId),
      ),
    hasEmptyNotesAfter: (position) =>
      notesFramesAfter(position).some((notes) => notes.length === 0),
    detach: () => cdp.detach(),
  };
}

test("N shortcut adds a note preserved across reload, close, and restart", async ({
  page,
  context,
  createWorkspace,
}) => {
  const ws = await createWorkspace({ initialContent: buildScene() });
  const tracker = trackPutRequests(page);
  try {
    const first = await ws.openDetached();
    await page.goto(first.authURL);
    await waitForEditorReady(page, "1");
    await expectNotesCount(page, 0);

    const trigger = page.getByTestId("notes-trigger");
    await expect(trigger).toHaveAttribute("aria-expanded", "false");

    await page
      .locator("canvas.excalidraw__canvas.interactive")
      .click({ position: { x: 290, y: 260 } });
    await expect
      .poll(async () => {
        const selection = await runInspectJSON(ws.run, [
          "--selected",
          ws.filePath,
        ]);
        return selection.selection?.selectedElementIds ?? [];
      })
      .toEqual(["api-box"]);

    const baseline = await captureReviewBaseline(page, ws.filePath, tracker);

    await page.keyboard.press("n");
    await expect(trigger).toHaveAttribute("aria-expanded", "true");
    const composer = page.getByTestId("note-composer");
    await expect(composer).toBeVisible();
    const composerChip = noteTargetChip(composer, "api-box");
    await expect(composerChip).toBeVisible();
    await expect(composerChip).toHaveAttribute("data-missing", "false");
    await expect(composerChip).toHaveAttribute("title", "rectangle (api-box)");

    await page.getByTestId("note-composer-input").fill(NOTE_BODY);
    await page.getByTestId("note-composer-save").click();
    await expect(page.getByTestId("note-card")).toHaveCount(1);

    const notes = await listNotes(ws);
    expect(notes).toHaveLength(1);
    const note = notes[0];
    expect(note.elementIds).toEqual(["api-box"]);
    expect(note.body).toBe(NOTE_BODY);
    expect(note.createdAt).not.toBe("");
    expect(Number.isNaN(Date.parse(note.createdAt))).toBe(false);
    await expectSavedNoteCard(page, note);
    await expect(page.getByTestId("note-composer")).toHaveCount(0);
    await assertReviewBaselineUnchanged(page, ws.filePath, tracker, baseline);

    await page.reload();
    await waitForEditorReady(page, "1");
    await expectNotesCount(page, 1);
    expect(tracker.requests).toHaveLength(baseline.putCount);
    expect(await snapshotDisk(ws.filePath)).toEqual(baseline.disk);
    await openNotesSidebar(page);
    expect(await listNotes(ws)).toEqual(notes);
    await expectSavedNoteCard(page, note);
    await assertReviewBaselineUnchanged(page, ws.filePath, tracker, baseline);

    await page.close();
    await expect
      .poll(async () => (await ws.probeHealth(first.authURL)).tabs)
      .toBe(0);
    expect(tracker.requests).toHaveLength(baseline.putCount);
    expect(await snapshotDisk(ws.filePath)).toEqual(baseline.disk);

    const close = await ws.run(["close", ws.filePath]);
    expect(close.code).toBe(0);
    expect(close.stderr).toBe("");
    await expect(ws.probeHealth(first.authURL, 500)).rejects.toThrow();
    expect(await ws.isRegistered()).toBe(false);
    expect(await listNotes(ws)).toEqual(notes);

    const second = await ws.openDetached();
    expect(isSameSessionIdentity(first.authURL, second.authURL)).toBe(false);
    const secondPage = await context.newPage();
    const secondTracker = trackPutRequests(secondPage);
    try {
      await secondPage.goto(second.authURL);
      await waitForEditorReady(secondPage, "1");
      await expectNotesCount(secondPage, 1);
      expect(await snapshotDisk(ws.filePath)).toEqual(baseline.disk);

      const secondBaseline = await captureReviewBaseline(
        secondPage,
        ws.filePath,
        secondTracker,
      );
      expect(secondBaseline.disk).toEqual(baseline.disk);
      expect(secondBaseline.putCount).toBe(0);
      expect(secondBaseline.revision).toBe("1");

      await openNotesSidebar(secondPage);
      expect(await listNotes(ws)).toEqual(notes);
      await expectSavedNoteCard(secondPage, note);
      await assertReviewBaselineUnchanged(
        secondPage,
        ws.filePath,
        secondTracker,
        secondBaseline,
      );
    } finally {
      secondTracker.dispose();
      await secondPage.close();
    }
  } finally {
    tracker.dispose();
  }
});

test("focusing an offscreen note selects its target without zoom change or save until the next drawer edit", async ({
  page,
  startExcaly,
}) => {
  const excaly = await startExcaly({ initialContent: buildFocusScene() });
  const tracker = trackPutRequests(page);
  try {
    await page.goto(excaly.authURL);
    await waitForEditorReady(page, "1");
    await expectNotesCount(page, 0);

    const baseline = await captureReviewBaseline(
      page,
      excaly.filePath,
      tracker,
    );

    const created = await page.evaluate(
      async ({ elementId, body }) => {
        const response = await fetch("/api/notes", {
          method: "POST",
          credentials: "same-origin",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ elementIds: [elementId], body }),
        });
        const note = (await response.json()) as ReviewNote;
        return { status: response.status, note };
      },
      { elementId: TARGET_ID, body: FOCUS_NOTE_BODY },
    );
    expect(created.status).toBe(201);
    expect(created.note.elementIds).toEqual([TARGET_ID]);
    expect(created.note.body).toBe(FOCUS_NOTE_BODY);

    await expectNotesCount(page, 1);
    await openNotesSidebar(page);
    expect(await listNotes(excaly)).toEqual([created.note]);
    await expectSavedNoteCard(page, created.note);
    await assertReviewBaselineUnchanged(
      page,
      excaly.filePath,
      tracker,
      baseline,
    );

    await expect
      .poll(async () => {
        const summary = await runInspectJSON(excaly.run, [
          "--selected",
          excaly.filePath,
        ]);
        const viewport = summary.selection?.viewport;
        return viewport !== null && viewport !== undefined;
      })
      .toBe(true);

    const initialSummary = await runInspectJSON(excaly.run, [
      "--selected",
      excaly.filePath,
    ]);
    expect(initialSummary.notice).toBe(PROMPT_INJECTION_NOTICE);
    expect(initialSummary.file).toBe(excaly.filePath);
    expect(initialSummary.notesError).toBeUndefined();
    expect(initialSummary.selection?.selectedElementIds).toEqual([]);
    const initialViewport = expectFiniteViewport(
      initialSummary.selection?.viewport,
    );
    const sceneSummary = await runInspectJSON(excaly.run, [excaly.filePath]);
    expect(sceneSummary.notice).toBe(PROMPT_INJECTION_NOTICE);
    expect(sceneSummary.file).toBe(excaly.filePath);
    expect(sceneSummary.notesError).toBeUndefined();
    const targetNode = sceneSummary.nodes.find((node) => node.id === TARGET_ID);
    if (targetNode === undefined) {
      throw new Error("target node missing from scene inspection");
    }
    const targetBounds = targetNode.bounds;
    expect(
      targetBounds.x + targetBounds.width <= initialViewport.x ||
        targetBounds.x >= initialViewport.x + initialViewport.width ||
        targetBounds.y + targetBounds.height <= initialViewport.y ||
        targetBounds.y >= initialViewport.y + initialViewport.height,
    ).toBe(true);

    await noteCard(page, created.note.id)
      .getByTestId("note-focus-button")
      .click();

    await expect
      .poll(async () => {
        const summary = await runInspectJSON(excaly.run, [
          "--selected",
          excaly.filePath,
        ]);
        const selected = summary.selection?.selectedElementIds ?? [];
        const viewport = summary.selection?.viewport;
        const node = summary.nodes.find(
          (candidate) => candidate.id === TARGET_ID,
        );
        if (viewport === null || viewport === undefined || node === undefined) {
          return { selected, centerInView: false, zoomUnchanged: false };
        }
        const centerX = node.bounds.x + node.bounds.width / 2;
        const centerY = node.bounds.y + node.bounds.height / 2;
        const centerInView =
          centerX >= viewport.x &&
          centerX <= viewport.x + viewport.width &&
          centerY >= viewport.y &&
          centerY <= viewport.y + viewport.height;
        return {
          selected,
          centerInView,
          zoomUnchanged: viewport.zoom === initialViewport.zoom,
        };
      })
      .toEqual({
        selected: [TARGET_ID],
        centerInView: true,
        zoomUnchanged: true,
      });

    const focusedSummary = await runInspectJSON(excaly.run, [
      "--selected",
      excaly.filePath,
    ]);
    expect(focusedSummary.notice).toBe(PROMPT_INJECTION_NOTICE);
    expect(focusedSummary.file).toBe(excaly.filePath);
    expect(focusedSummary.notesError).toBeUndefined();
    expectFiniteViewport(focusedSummary.selection?.viewport);

    await assertReviewBaselineUnchanged(
      page,
      excaly.filePath,
      tracker,
      baseline,
    );

    const putResponsesBefore = tracker.responses.length;
    await drawRectangle(page, { x: 220, y: 220 }, { x: 420, y: 360 });
    await expect
      .poll(() =>
        tracker.responses
          .slice(putResponsesBefore)
          .some((response) => response.status === 200),
      )
      .toBe(true);
    expect(tracker.requests.length).toBeGreaterThan(baseline.putCount);

    const badge = page.getByTestId("sync-status-badge");
    await expect
      .poll(async () => Number(await badge.getAttribute("data-revision")))
      .toBeGreaterThan(Number(baseline.revision));
    await expect(badge).toHaveAttribute("data-status", /^(saved|connected)$/);

    const originalRectangleIds = new Set([DECOY_ID, TARGET_ID]);
    const newRectangleIds = async (): Promise<string[]> => {
      const scene = await readDiskScene(excaly.filePath);
      return scene.elements
        .filter((element) => element.type === "rectangle" && !element.isDeleted)
        .map((element) => element.id)
        .filter((id) => !originalRectangleIds.has(id));
    };
    await expect.poll(async () => (await newRectangleIds()).length).toBe(1);
    const [newRectangleId] = await newRectangleIds();
    expect(newRectangleId).toBeDefined();
    expect(newRectangleId).not.toBe(DECOY_ID);
    expect(newRectangleId).not.toBe(TARGET_ID);

    const savedScene = await readDiskScene(excaly.filePath);
    const liveRectangleIds = savedScene.elements
      .filter((element) => element.type === "rectangle" && !element.isDeleted)
      .map((element) => element.id);
    expect(liveRectangleIds).toEqual(
      expect.arrayContaining([DECOY_ID, TARGET_ID, newRectangleId]),
    );
  } finally {
    tracker.dispose();
  }
});

test("confirmed deletion and live CLI clear update the existing event stream", async ({
  page,
  startExcaly,
}) => {
  const excaly = await startExcaly({ initialContent: buildScene() });
  const tracker = trackPutRequests(page);
  try {
    const stream = await observeEventStream(page);
    try {
      await page.goto(excaly.authURL);
      await waitForEditorReady(page, "1");
      await expectNotesCount(page, 0);
      await expect.poll(() => stream.requestIds().length).toBe(1);
      const eventsRequestId = stream.requestIds()[0];
      const baseline = await captureReviewBaseline(
        page,
        excaly.filePath,
        tracker,
      );

      await page
        .locator("canvas.excalidraw__canvas.interactive")
        .click({ position: { x: 290, y: 260 } });
      await expect
        .poll(async () => {
          const selection = await runInspectJSON(excaly.run, [
            "--selected",
            excaly.filePath,
          ]);
          return selection.selection?.selectedElementIds ?? [];
        })
        .toEqual(["api-box"]);

      const firstNote = await addNote(page, excaly, "First review note");
      expect(firstNote.elementIds).toEqual(["api-box"]);
      await expectSavedNoteCard(page, firstNote);

      await deleteNoteConfirmed(page, excaly, firstNote);
      await expect(page.getByTestId("note-card")).toHaveCount(0);
      await expect(page.getByTestId("notes-empty")).toBeVisible();
      expect(await listNotes(excaly)).toEqual([]);

      const secondCursor = stream.cursor();
      const secondNote = await addNote(page, excaly, SECOND_NOTE_BODY);
      expect(secondNote.id).not.toBe(firstNote.id);
      expect(secondNote.elementIds).toEqual(["api-box"]);
      await expectSavedNoteCard(page, secondNote);
      await expect
        .poll(() => stream.hasNoteAfter(secondCursor, secondNote.id))
        .toBe(true);
      await assertReviewBaselineUnchanged(
        page,
        excaly.filePath,
        tracker,
        baseline,
      );

      const clearCursor = stream.cursor();
      const clear = await excaly.run([
        "notes",
        "clear",
        excaly.filePath,
        "--json",
      ]);
      expect(clear.code).toBe(0);
      expect(clear.stderr).toBe("");
      const clearJSON: unknown = JSON.parse(clear.stdout);
      validateJSONContract(
        "notes-clear",
        clearJSON,
        "excaly notes clear --json",
      );
      const clearPayload = clearJSON as {
        notesFile: string;
        cleared: number;
      };
      expect(clearPayload.cleared).toBe(1);
      expect(typeof clearPayload.notesFile).toBe("string");

      await expect
        .poll(() => stream.hasEmptyNotesAfter(clearCursor))
        .toBe(true);
      await expect(page.getByTestId("notes-empty")).toBeVisible();
      await expect(page.getByTestId("notes-sidebar-count")).toHaveText("0");
      await expectNotesCount(page, 0);
      await expect(page.getByTestId("note-card")).toHaveCount(0);
      expect(await listNotes(excaly)).toEqual([]);
      expect(stream.requestIds()).toEqual([eventsRequestId]);
      expect(
        stream
          .allMessages()
          .every((message) => message.requestId === eventsRequestId),
      ).toBe(true);
      await assertReviewBaselineUnchanged(
        page,
        excaly.filePath,
        tracker,
        baseline,
      );
    } finally {
      await stream.detach();
    }
  } finally {
    tracker.dispose();
  }
});

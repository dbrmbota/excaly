import type { Page } from "@playwright/test";
import { expect, test } from "./fixtures";
import {
  makeRectangleElement,
  makeScene,
  makeTextElement,
  PROMPT_INJECTION_NOTICE,
  runInspectJSON,
  trackPutRequests,
  waitForEditorReady,
} from "./helpers";
import {
  addNote,
  assertReviewBaselineUnchanged,
  captureReviewBaseline,
  expectNotesCount,
  listNotes,
  noteCard,
  noteTargetChip,
  type ReviewFixture,
  startWait,
  submitAndReceive,
  submitOnce,
} from "./review-helpers";

const TARGET_ID = "api-box";
const LABEL_ID = "api-label";
const NOTE_BODY = "Update this box label";
const GLOBAL_NOTE =
  "Rename the box label to Orders API without resizing the box";

function buildLabeledScene(): string {
  return makeScene({
    elements: [
      makeRectangleElement(TARGET_ID, {
        x: 200,
        y: 200,
        width: 180,
        height: 120,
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
        y: 248,
        width: 40,
        height: 25,
        fontSize: 20,
        textAlign: "center",
        verticalAlign: "middle",
        containerId: TARGET_ID,
        roughness: 0,
        roundness: null,
        index: "a1",
      }),
    ],
  });
}

async function selectTarget(page: Page, excaly: ReviewFixture): Promise<void> {
  await page
    .locator("canvas.excalidraw__canvas.interactive")
    .click({ position: { x: 230, y: 230 } });
  await expect
    .poll(async () => {
      const selection = await runInspectJSON(excaly.run, [
        "--selected",
        excaly.filePath,
      ]);
      return selection.selection?.selectedElementIds ?? [];
    })
    .toEqual([TARGET_ID]);
}

test("submit delivers verdict, comment, full note, labeled target and revision to the waiting CLI", async ({
  page,
  startExcaly,
}) => {
  const excaly = await startExcaly({ initialContent: buildLabeledScene() });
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
    await selectTarget(page, excaly);

    const savedNote = await addNote(page, excaly, NOTE_BODY);
    expect(savedNote.elementIds).toEqual([TARGET_ID]);
    const card = noteCard(page, savedNote.id);
    await expect(card).toBeVisible();
    const chip = noteTargetChip(card, TARGET_ID);
    await expect(chip).toHaveAttribute("data-missing", "false");
    await expect(chip).toHaveAttribute("title", "API (api-box)");
    await assertReviewBaselineUnchanged(
      page,
      excaly.filePath,
      tracker,
      baseline,
    );

    const wait = startWait(excaly);
    await page.getByTestId("notes-done-reviewing-button").click();
    const verdictSelect = page.getByTestId("verdict-select");
    await expect(verdictSelect).toBeVisible();
    await verdictSelect.selectOption("changes_requested");
    await page.getByTestId("verdict-global-note").fill(GLOBAL_NOTE);

    const received = await submitAndReceive(page, excaly, wait, {
      verdict: "changes_requested",
      globalNote: GLOBAL_NOTE,
    });
    expect(received.attempts).toBeLessThanOrEqual(3);

    const outcome = received.result;
    expect(outcome.notice).toBe(PROMPT_INJECTION_NOTICE);
    expect(outcome.file).toBe(excaly.filePath);
    expect(outcome.verdict).toBe("changes_requested");
    expect(outcome.globalNote).toBe(GLOBAL_NOTE);
    expect(outcome.revision).toBe(Number(baseline.revision));
    expect(outcome.notes).toEqual([savedNote]);
    expect(outcome.elements).toEqual([
      { id: TARGET_ID, type: "rectangle", label: "API" },
    ]);
    expect(outcome.unresolvedIds).toEqual([]);
    expect(outcome.contextError).toBeUndefined();

    await expect(page.getByTestId("notes-mutation-notice")).toHaveText(
      "Review delivered to waiting agent.",
    );
    expect(await listNotes(excaly)).toEqual([savedNote]);
    await assertReviewBaselineUnchanged(
      page,
      excaly.filePath,
      tracker,
      baseline,
    );
  } finally {
    tracker.dispose();
  }
});

test("submit without a waiter shows frozen no-waiter fallback without success", async ({
  page,
  startExcaly,
}) => {
  const excaly = await startExcaly({ initialContent: buildLabeledScene() });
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
    await selectTarget(page, excaly);

    const savedNote = await addNote(page, excaly, NOTE_BODY);
    await page.getByTestId("notes-done-reviewing-button").click();
    const verdictSelect = page.getByTestId("verdict-select");
    await expect(verdictSelect).toBeVisible();
    await verdictSelect.selectOption("changes_requested");
    await page.getByTestId("verdict-global-note").fill(GLOBAL_NOTE);

    const response = await submitOnce(page);
    expect(response.status).toBe(200);
    expect(response.delivered).toBe(false);

    const banner = page.getByTestId("verdict-fallback-banner");
    await expect(banner).toBeVisible();
    await expect(banner).toHaveAttribute("data-reason", "no_waiter");
    const summary = page.getByTestId("verdict-attempt-summary");
    await expect(summary).toContainText("Changes requested");
    await expect(summary).toContainText(GLOBAL_NOTE);
    await expect(summary).toContainText("1 note");
    const copyButton = page.getByTestId("verdict-copy-button");
    await expect(copyButton).toBeVisible();
    await expect(copyButton).toBeEnabled();
    await expect(copyButton).toHaveText("Copy for Agent");
    const tryAgainButton = page.getByTestId("verdict-try-again-button");
    await expect(tryAgainButton).toBeVisible();
    await expect(tryAgainButton).toBeEnabled();
    await expect(tryAgainButton).toHaveText("Try again");
    await expect(page.getByTestId("verdict-form")).toBeVisible();
    await expect(page.getByTestId("verdict-submit-button")).toHaveCount(0);
    await expect(page.getByTestId("notes-mutation-notice")).toHaveCount(0);
    expect(await listNotes(excaly)).toEqual([savedNote]);
    await assertReviewBaselineUnchanged(
      page,
      excaly.filePath,
      tracker,
      baseline,
    );
  } finally {
    tracker.dispose();
  }
});

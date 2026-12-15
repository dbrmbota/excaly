import type { Locator, Page } from "@playwright/test";
import { expect } from "@playwright/test";
import {
  assertNoUnexpectedWrites,
  type DiskSnapshot,
  PROMPT_INJECTION_NOTICE,
  type PutTracker,
  snapshotDisk,
} from "./helpers";
import { validateJSONContract } from "./json-contracts";
import type { RunOptions, RunResult } from "./workspace";

export interface ReviewNote {
  readonly id: string;
  readonly elementIds: readonly string[];
  readonly body: string;
  readonly createdAt: string;
}

export type ReviewVerdict =
  "approved" | "approved_with_notes" | "changes_requested";

export interface ReviewTarget {
  readonly id: string;
  readonly type: string;
  readonly label?: string;
  readonly containerId?: string;
}

export interface ReviewWaitResult {
  readonly notice: string;
  readonly file: string;
  readonly verdict: string;
  readonly globalNote: string;
  readonly revision: number;
  readonly notes: readonly ReviewNote[];
  readonly elements: readonly ReviewTarget[];
  readonly unresolvedIds: readonly string[];
  readonly contextError?: string;
}

export interface ReviewFixture {
  readonly filePath: string;
  readonly run: (
    args: readonly string[],
    options?: RunOptions,
  ) => Promise<RunResult>;
}

export interface ReviewBaseline {
  readonly disk: DiskSnapshot;
  readonly putCount: number;
  readonly revision: string;
}

function parseWaitResult(
  result: RunResult,
  fixture: ReviewFixture,
): ReviewWaitResult {
  expect(result.code, `review wait stderr: ${result.stderr}`).toBe(0);
  expect(result.stderr).toBe("");
  const parsed: unknown = JSON.parse(result.stdout);
  validateJSONContract("review-wait", parsed, "excaly review wait --json");
  const waitResult = parsed as ReviewWaitResult;
  expect(waitResult.notice).toBe(PROMPT_INJECTION_NOTICE);
  expect(waitResult.file).toBe(fixture.filePath);
  expect(typeof waitResult.verdict).toBe("string");
  expect(typeof waitResult.globalNote).toBe("string");
  expect(typeof waitResult.revision).toBe("number");
  expect(Number.isInteger(waitResult.revision)).toBe(true);
  expect(Array.isArray(waitResult.notes)).toBe(true);
  expect(Array.isArray(waitResult.elements)).toBe(true);
  expect(Array.isArray(waitResult.unresolvedIds)).toBe(true);
  expect(waitResult.contextError).toBeUndefined();
  return waitResult;
}

export interface ReviewWaitRound {
  readonly result: Promise<ReviewWaitResult>;
  failure(): Error | null;
  isPending(): boolean;
}

export function startWait(fixture: ReviewFixture): ReviewWaitRound {
  let failure: Error | null = null;
  let settled = false;
  const result = (async () => {
    try {
      const res = await fixture.run(
        ["review", "wait", fixture.filePath, "--json", "--timeout", "15s"],
        { timeoutMs: 20_000 },
      );
      const parsed = parseWaitResult(res, fixture);
      settled = true;
      return parsed;
    } catch (err: unknown) {
      failure = err instanceof Error ? err : new Error(String(err));
      settled = true;
      throw failure;
    }
  })();
  void result.catch(() => {});
  return {
    result,
    failure: () => failure,
    isPending: () => !settled,
  };
}

export interface SubmitResult {
  readonly status: number;
  readonly delivered: boolean;
}

export async function submitOnce(page: Page): Promise<SubmitResult> {
  const responsePromise = page.waitForResponse(
    (response) => {
      try {
        return (
          response.request().method() === "POST" &&
          new URL(response.url()).pathname === "/api/review/submit"
        );
      } catch {
        return false;
      }
    },
    { timeout: 10_000 },
  );
  await page.getByTestId("verdict-submit-button").click();
  const response = await responsePromise;
  const status = response.status();
  let body: unknown;
  try {
    body = await response.json();
  } catch {
    throw new Error(
      `POST /api/review/submit returned malformed JSON (status ${status})`,
    );
  }
  const delivered = (body as { delivered?: unknown } | null | undefined)
    ?.delivered;
  if (status !== 200 || typeof delivered !== "boolean") {
    throw new Error(
      `POST /api/review/submit failed: status ${status}, delivered ${String(delivered)}`,
    );
  }
  return { status, delivered };
}

function notesEqual(
  left: readonly ReviewNote[],
  right: readonly ReviewNote[],
): boolean {
  if (left.length !== right.length) {
    return false;
  }
  for (let index = 0; index < left.length; index += 1) {
    const a = left[index];
    const b = right[index];
    if (
      a.id !== b.id ||
      a.body !== b.body ||
      a.createdAt !== b.createdAt ||
      a.elementIds.length !== b.elementIds.length ||
      a.elementIds.some((id, position) => id !== b.elementIds[position])
    ) {
      return false;
    }
  }
  return true;
}

const MAX_RESUBMISSIONS = 2;
const MISS_BUDGET_MS = 3_000;

export async function submitAndReceive(
  page: Page,
  fixture: ReviewFixture,
  wait: ReviewWaitRound,
  expected: { readonly verdict: ReviewVerdict; readonly globalNote: string },
): Promise<{ readonly result: ReviewWaitResult; readonly attempts: number }> {
  const attemptNotes = await listNotes(fixture);
  let attempts = 0;
  let resubmissions = 0;
  let firstMissAt: number | null = null;

  while (true) {
    const attempt = attempts + 1;
    const failure = wait.failure();
    if (failure !== null) {
      throw new Error(
        `attempt ${attempt}: review wait failed before submit: ${failure.message}`,
        { cause: failure },
      );
    }
    if (!wait.isPending()) {
      throw new Error(`attempt ${attempt}: review wait settled before submit`);
    }
    attempts = attempt;
    const response = await submitOnce(page);
    if (response.delivered) {
      await expect(
        page.getByTestId("notes-mutation-notice"),
        `attempt ${attempts}: delivered notice missing`,
      ).toHaveText("Review delivered to waiting agent.");
      const result = await wait.result;
      return { result, attempts };
    }

    const missAt: number = firstMissAt ?? Date.now();
    firstMissAt = missAt;
    const banner = page.getByTestId("verdict-fallback-banner");
    try {
      await expect(banner).toBeVisible({ timeout: 2_000 });
      await expect(banner).toHaveAttribute("data-reason", "no_waiter");
    } catch (err: unknown) {
      throw new Error(
        `attempt ${attempts}: delivered=false without explicit no_waiter banner`,
        { cause: err },
      );
    }

    const pendingFailure = wait.failure();
    if (pendingFailure !== null) {
      throw new Error(
        `attempt ${attempts}: review wait failed after confirmed miss: ${pendingFailure.message}`,
        { cause: pendingFailure },
      );
    }
    if (!wait.isPending()) {
      throw new Error(
        `attempt ${attempts}: review wait is no longer pending after confirmed miss`,
      );
    }

    const elapsed = Date.now() - missAt;
    if (resubmissions >= MAX_RESUBMISSIONS || elapsed > MISS_BUDGET_MS) {
      throw new Error(
        `attempt ${attempts}: delivered=false (no_waiter) after ${attempts} attempts, ${resubmissions} resubmissions within ${elapsed}ms; resubmission budget exhausted`,
      );
    }

    await page.getByTestId("verdict-try-again-button").click();
    const verdictSelect = page.getByTestId("verdict-select");
    await expect(verdictSelect).toBeVisible({ timeout: 2_000 });
    const currentVerdict = await verdictSelect.inputValue();
    const currentGlobalNote = await page
      .getByTestId("verdict-global-note")
      .inputValue();
    if (
      currentVerdict !== expected.verdict ||
      currentGlobalNote !== expected.globalNote
    ) {
      throw new Error(
        `attempt ${attempts}: re-opened form diverged from frozen verdict/comment; refusing to resend`,
      );
    }
    const liveNotes = await listNotes(fixture);
    if (!notesEqual(liveNotes, attemptNotes)) {
      throw new Error(
        `attempt ${attempts}: live notes diverged from frozen attempt; refusing to resend`,
      );
    }
    resubmissions += 1;
  }
}

export async function listNotes(fixture: ReviewFixture): Promise<ReviewNote[]> {
  const res = await fixture.run(["notes", "list", fixture.filePath, "--json"]);
  expect(res.code, `notes list stderr: ${res.stderr}`).toBe(0);
  expect(res.stderr).toBe("");
  const parsed: unknown = JSON.parse(res.stdout);
  validateJSONContract("notes-list", parsed, "excaly notes list --json");
  const notesList = parsed as {
    notice: unknown;
    file: unknown;
    notes: ReviewNote[];
  };
  expect(notesList.notice).toBe(PROMPT_INJECTION_NOTICE);
  expect(notesList.file).toBe(fixture.filePath);
  expect(Array.isArray(notesList.notes)).toBe(true);
  return notesList.notes;
}

export function noteCard(page: Page, noteId: string): Locator {
  return page.locator(`[data-testid="note-card"][data-note-id="${noteId}"]`);
}

export function noteTargetChip(
  scope: Page | Locator,
  elementId: string,
): Locator {
  return scope.locator(
    `[data-testid="note-target-chip"][data-element-id="${elementId}"]`,
  );
}

export async function expectNotesCount(
  page: Page,
  count: number,
): Promise<void> {
  await expect(page.getByTestId("notes-trigger")).toHaveAccessibleName(
    `Notes (${count})`,
  );
}

export async function openNotesSidebar(page: Page): Promise<void> {
  const trigger = page.getByTestId("notes-trigger");
  if ((await trigger.getAttribute("aria-expanded")) !== "true") {
    await trigger.click();
  }
  await expect(trigger).toHaveAttribute("aria-expanded", "true");
  await expect(page.getByTestId("notes-sidebar-body")).toBeVisible();
  await expect(page.getByTestId("notes-loading")).toHaveCount(0);
}

export async function addNote(
  page: Page,
  fixture: ReviewFixture,
  body: string,
): Promise<ReviewNote> {
  await openNotesSidebar(page);
  const before = await listNotes(fixture);
  const beforeIds = new Set(before.map((note) => note.id));
  const cards = page.getByTestId("note-card");
  await expect(cards).toHaveCount(before.length);
  const addButton = page.getByTestId("notes-add-button");
  await expect(addButton).toBeEnabled();
  await addButton.click();
  const composer = page.getByTestId("note-composer");
  await expect(composer).toBeVisible();
  await page.getByTestId("note-composer-input").fill(body);
  await page.getByTestId("note-composer-save").click();
  await expect(composer).toHaveCount(0);
  await expect(cards).toHaveCount(before.length + 1);
  const after = await listNotes(fixture);
  expect(after).toHaveLength(before.length + 1);
  const created = after.filter((note) => !beforeIds.has(note.id));
  expect(created).toHaveLength(1);
  const note = created[0];
  expect(note.body).toBe(body);
  await expect(noteCard(page, note.id)).toBeVisible();
  return note;
}

export async function deleteNoteConfirmed(
  page: Page,
  fixture: ReviewFixture,
  note: ReviewNote,
): Promise<void> {
  await openNotesSidebar(page);
  const card = noteCard(page, note.id);
  await expect(card).toBeVisible();
  expect((await listNotes(fixture)).some((item) => item.id === note.id)).toBe(
    true,
  );
  await card.getByTestId("note-delete-button").click();
  const confirmPanel = card.getByTestId("note-delete-confirm-panel");
  await expect(confirmPanel).toBeVisible();
  await expect(card).toBeVisible();
  expect((await listNotes(fixture)).some((item) => item.id === note.id)).toBe(
    true,
  );
  await confirmPanel.getByTestId("note-delete-confirm").click();
  await expect(card).toHaveCount(0);
  await expect
    .poll(async () =>
      (await listNotes(fixture)).some((item) => item.id === note.id),
    )
    .toBe(false);
}

export async function closeNotesSidebar(page: Page): Promise<void> {
  const trigger = page.getByTestId("notes-trigger");
  if ((await trigger.getAttribute("aria-expanded")) === "true") {
    await trigger.click();
  }
  await expect(trigger).toHaveAttribute("aria-expanded", "false");
  await expect(page.getByTestId("notes-sidebar-body")).toHaveCount(0);
}

export async function captureReviewBaseline(
  page: Page,
  filePath: string,
  tracker: PutTracker,
): Promise<ReviewBaseline> {
  const disk = await snapshotDisk(filePath);
  const badge = page.getByTestId("sync-status-badge");
  await expect(badge).toHaveAttribute("data-status", /^(saved|connected)$/);
  const revision = await badge.getAttribute("data-revision");
  expect(revision).not.toBeNull();
  expect(revision).not.toBe("");
  return {
    disk,
    putCount: tracker.requests.length,
    revision: revision ?? "",
  };
}

export async function assertReviewBaselineUnchanged(
  page: Page,
  filePath: string,
  tracker: PutTracker,
  baseline: ReviewBaseline,
): Promise<void> {
  expect(tracker.requests).toHaveLength(baseline.putCount);
  expect(await snapshotDisk(filePath)).toEqual(baseline.disk);
  const badge = page.getByTestId("sync-status-badge");
  await expect(badge).toHaveAttribute("data-status", /^(saved|connected)$/);
  await expect(badge).toHaveAttribute("data-revision", baseline.revision);
  await assertNoUnexpectedWrites(page, filePath, tracker, baseline.disk);
  expect(tracker.requests).toHaveLength(baseline.putCount);
  expect(await snapshotDisk(filePath)).toEqual(baseline.disk);
}

import { expect, test } from "./fixtures";
import {
  assertNoUnexpectedWrites,
  drawRectangle,
  panAndZoom,
  readDiskScene,
  snapshotDisk,
  trackPutRequests,
  waitForEditorReady,
} from "./helpers";

test("browser edits are saved to disk and pan/zoom does not write", async ({
  page,
  startExcaly,
}) => {
  const excaly = await startExcaly();
  const tracker = trackPutRequests(page);
  await page.goto(excaly.authURL);
  await waitForEditorReady(page, "1");

  const initial = await readDiskScene(excaly.filePath);
  expect(initial.elements.filter((e) => !e.isDeleted)).toHaveLength(0);
  expect(tracker.requests).toHaveLength(0);
  await assertNoUnexpectedWrites(
    page,
    excaly.filePath,
    tracker,
    await snapshotDisk(excaly.filePath),
  );

  await drawRectangle(page, { x: 220, y: 220 }, { x: 420, y: 360 });
  await expect
    .poll(async () => {
      const scene = await readDiskScene(excaly.filePath);
      return scene.elements.filter(
        (e) => e.type === "rectangle" && !e.isDeleted,
      ).length;
    })
    .toBe(1);

  const badge = page.getByTestId("sync-status-badge");
  await expect
    .poll(async () => Number(await badge.getAttribute("data-revision")))
    .toBeGreaterThanOrEqual(2);
  await expect(badge).toHaveAttribute("data-status", /^(saved|connected)$/);

  const before = await snapshotDisk(excaly.filePath);
  await panAndZoom(page);
  await assertNoUnexpectedWrites(page, excaly.filePath, tracker, before);
  tracker.dispose();
});

import { expect, test } from "./fixtures";
import {
  drawRectangle,
  makeRectangleElement,
  makeScene,
  readDiskScene,
  readLiveSceneElements,
  sampleStaticCanvasColor,
  snapshotDisk,
  trackPutRequests,
  waitForEditorReady,
} from "./helpers";

test("conflicting save reloads the disk scene with a notice", async ({
  page,
  startExcaly,
}) => {
  const excaly = await startExcaly({ debounceMs: 3000 });
  const tracker = trackPutRequests(page);
  await page.goto(excaly.authURL);
  await waitForEditorReady(page, "1");

  const apiResponse = await page.request.get(`${excaly.baseURL}api/file`);
  expect(apiResponse.ok()).toBe(true);
  const apiBody = (await apiResponse.json()) as { testDebounceMs?: number };
  expect(apiBody.testDebounceMs).toBe(3000);

  await drawRectangle(page, { x: 220, y: 220 }, { x: 420, y: 360 });
  const badge = page.getByTestId("sync-status-badge");
  await expect(badge).toHaveAttribute("data-status", "saving");
  expect(tracker.requests).toHaveLength(0);

  await excaly.writeDiskAtomic(
    makeScene({
      viewBackgroundColor: "#ffe3e3",
      elements: [
        makeRectangleElement("disk-winner-1", {
          x: 200,
          y: 200,
          width: 180,
          height: 120,
          backgroundColor: "#ffe3e3",
        }),
      ],
    }),
  );
  const diskBefore = await snapshotDisk(excaly.filePath);

  await expect.poll(() => tracker.responses.at(-1)?.status).toBe(409);

  const notice = page.getByTestId("conflict-notice");
  await expect(notice).toBeVisible();
  await expect(notice).toHaveAttribute("data-state", "open");
  await expect(notice).toHaveAttribute("data-revision", "2");
  await expect(badge).toHaveAttribute("data-revision", "2");
  await expect
    .poll(() => sampleStaticCanvasColor(page, 640, 600))
    .toBe("#ffe3e3");

  const live = (await readLiveSceneElements(page)).filter((e) => !e.isDeleted);
  expect(live.map((e) => e.id)).toEqual(["disk-winner-1"]);

  const diskScene = await readDiskScene(excaly.filePath);
  expect(
    diskScene.elements.filter((e) => !e.isDeleted).map((e) => e.id),
  ).toEqual(["disk-winner-1"]);
  const diskAfter = await snapshotDisk(excaly.filePath);
  expect(diskAfter.ino).toBe(diskBefore.ino);
  expect(diskAfter.mtimeMs).toBe(diskBefore.mtimeMs);
  expect(diskAfter.content).toBe(diskBefore.content);
  expect(tracker.requests).toHaveLength(1);
  tracker.dispose();
});

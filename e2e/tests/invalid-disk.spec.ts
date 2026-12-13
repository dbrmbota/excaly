import { expect, test } from "./fixtures";
import {
  assertNoUnexpectedWrites,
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

const INVALID_JSON = "{not valid json";

test("invalid disk pauses sync and recovers via disk fix or force overwrite", async ({
  page,
  startExcaly,
}) => {
  const excaly = await startExcaly({
    initialContent: makeScene({
      viewBackgroundColor: "#e7f5ff",
      elements: [
        makeRectangleElement("initial-valid-rect", {
          x: 100,
          y: 100,
          width: 180,
          height: 120,
          backgroundColor: "#e7f5ff",
        }),
      ],
    }),
  });
  const tracker = trackPutRequests(page);
  await page.goto(excaly.authURL);
  await waitForEditorReady(page, "1");

  const badge = page.getByTestId("sync-status-badge");
  const banner = page.getByTestId("invalid-disk-banner");

  await excaly.writeDiskAtomic(INVALID_JSON);
  await expect(banner).toBeVisible();
  await expect(banner).toHaveAttribute("data-revision", "2");
  await expect(badge).toHaveAttribute("data-status", "paused");
  await expect(badge).toHaveAttribute("data-revision", "2");
  await expect
    .poll(() => sampleStaticCanvasColor(page, 640, 600))
    .toBe("#e7f5ff");
  expect(tracker.requests).toHaveLength(0);

  const invalidSnapshot = await snapshotDisk(excaly.filePath);
  await drawRectangle(page, { x: 400, y: 200 }, { x: 560, y: 320 });
  await assertNoUnexpectedWrites(
    page,
    excaly.filePath,
    tracker,
    invalidSnapshot,
  );
  expect(tracker.requests).toHaveLength(0);

  await excaly.writeDiskAtomic(
    makeScene({
      viewBackgroundColor: "#d3f9d8",
      elements: [
        makeRectangleElement("recovered-from-disk", {
          x: 200,
          y: 200,
          width: 180,
          height: 120,
          backgroundColor: "#d3f9d8",
        }),
      ],
    }),
  );
  await expect(banner).toBeHidden();
  await expect(badge).toHaveAttribute("data-status", "connected");
  await expect(badge).toHaveAttribute("data-revision", "3");
  await expect
    .poll(() => sampleStaticCanvasColor(page, 640, 600))
    .toBe("#d3f9d8");
  const recoveredLive = (await readLiveSceneElements(page)).filter(
    (e) => !e.isDeleted,
  );
  expect(recoveredLive.map((e) => e.id)).toContain("recovered-from-disk");

  await excaly.writeDiskAtomic(INVALID_JSON);
  await expect(banner).toBeVisible();
  await expect(banner).toHaveAttribute("data-revision", "4");
  await page.getByTestId("invalid-disk-overwrite").click();
  await page.getByTestId("invalid-disk-confirm").click();
  await expect.poll(() => tracker.responses.at(-1)?.status).toBe(200);
  await expect(banner).toBeHidden();
  await expect(badge).toHaveAttribute("data-revision", "5");
  await expect
    .poll(async () => {
      const scene = await readDiskScene(excaly.filePath);
      return scene.elements.filter((e) => !e.isDeleted).map((e) => e.id);
    })
    .toContain("recovered-from-disk");

  await drawRectangle(page, { x: 500, y: 200 }, { x: 640, y: 320 });
  await expect(badge).toHaveAttribute("data-revision", "6");
  await expect
    .poll(async () => {
      const scene = await readDiskScene(excaly.filePath);
      return scene.elements.filter((e) => !e.isDeleted).length;
    })
    .toBe(2);
  tracker.dispose();
});

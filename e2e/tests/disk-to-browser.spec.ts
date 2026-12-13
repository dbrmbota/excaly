import { expect, test } from "./fixtures";
import {
  assertNoUnexpectedWrites,
  makeRectangleElement,
  makeScene,
  makeTextElement,
  readLiveSceneElements,
  sampleStaticCanvasColor,
  snapshotDisk,
  trackPutRequests,
  waitForEditorReady,
} from "./helpers";

test("external disk edits are applied in the browser without echo writes", async ({
  page,
  startExcaly,
}) => {
  const excaly = await startExcaly({
    initialContent: makeScene({ elements: [], viewBackgroundColor: "#ffffff" }),
  });
  const tracker = trackPutRequests(page);
  await page.goto(excaly.authURL);
  await waitForEditorReady(page, "1");
  expect(tracker.requests).toHaveLength(0);

  await excaly.writeDiskAtomic(
    makeScene({
      viewBackgroundColor: "#d3f9d8",
      elements: [
        makeRectangleElement("disk-rect-1", {
          x: 200,
          y: 200,
          width: 180,
          height: 120,
          backgroundColor: "#d3f9d8",
        }),
        makeTextElement("disk-text-1", "from-disk-sse", {
          x: 220,
          y: 380,
          index: "a1",
        }),
      ],
    }),
  );
  const before = await snapshotDisk(excaly.filePath);

  const badge = page.getByTestId("sync-status-badge");
  await expect(badge).toHaveAttribute("data-revision", "2");
  await expect
    .poll(() => sampleStaticCanvasColor(page, 640, 600))
    .toBe("#d3f9d8");

  await assertNoUnexpectedWrites(page, excaly.filePath, tracker, before);
  expect(tracker.requests).toHaveLength(0);

  const live = (await readLiveSceneElements(page)).filter((e) => !e.isDeleted);
  expect(live.map((e) => e.id)).toEqual(
    expect.arrayContaining(["disk-rect-1", "disk-text-1"]),
  );
  expect(tracker.requests).toHaveLength(0);
  tracker.dispose();
});

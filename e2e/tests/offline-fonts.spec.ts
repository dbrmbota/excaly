import { expect, test } from "./fixtures";
import { makeScene, makeTextElement, waitForEditorReady } from "./helpers";

test("Excalifont loads from the local bundle with external requests blocked", async ({
  page,
  startExcaly,
}) => {
  const excaly = await startExcaly({
    initialContent: makeScene({
      elements: [
        makeTextElement("font-text-1", "hello-fonts", { x: 200, y: 200 }),
      ],
    }),
  });

  const blockedExternalRequests: string[] = [];
  const fontStatuses: number[] = [];
  await page.route("**/*", async (route) => {
    const url = new URL(route.request().url());
    const isHttp = url.protocol === "http:" || url.protocol === "https:";
    if (isHttp && url.hostname !== "127.0.0.1") {
      blockedExternalRequests.push(url.href);
      await route.abort();
      return;
    }
    await route.continue();
  });
  page.on("response", (response) => {
    const url = response.url();
    if (
      url.includes("/bundle/excalidraw/fonts/Excalifont/") &&
      url.endsWith(".woff2")
    ) {
      fontStatuses.push(response.status());
    }
  });

  await page.goto(excaly.authURL);
  await waitForEditorReady(page, "1");

  await expect
    .poll(() =>
      page.evaluate(
        () =>
          (
            window as unknown as {
              EXCALIDRAW_ASSET_PATH?: string;
            }
          ).EXCALIDRAW_ASSET_PATH,
      ),
    )
    .toBe("/bundle/excalidraw/");
  await expect
    .poll(() =>
      page.evaluate(() =>
        document.fonts.check('20px "Excalifont"', "hello-fonts"),
      ),
    )
    .toBe(true);
  await expect.poll(() => fontStatuses.length).toBeGreaterThan(0);
  expect(fontStatuses.every((status) => status === 200)).toBe(true);
  expect(blockedExternalRequests).toEqual([]);
});

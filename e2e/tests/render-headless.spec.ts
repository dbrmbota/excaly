import { chmod, readdir, readFile, writeFile } from "node:fs/promises";
import * as path from "node:path";
import { chromium } from "@playwright/test";
import { expect, test } from "./fixtures";
import { snapshotDisk } from "./helpers";
import {
  buildReferenceScene,
  inspectPngOnBlankPage,
  inspectSvgOnBlankPage,
  runRenderJSON,
} from "./render-helpers";

async function remainingHeadlessProfiles(tempDir: string): Promise<string[]> {
  const entries = await readdir(tempDir);
  return entries.filter((name) => name.startsWith("excaly-headless-"));
}

function quoteShellArg(value: string): string {
  return `'${value.replaceAll("'", "'\\''")}'`;
}

async function resolveHeadlessBrowserPath(tempDir: string): Promise<string> {
  const executable = chromium.executablePath();
  expect(path.isAbsolute(executable)).toBe(true);
  if (process.platform !== "linux") {
    return executable;
  }
  // Ubuntu 24.04 AppArmor blocks unprivileged userns for Playwright's Chromium binary.
  const wrapperPath = path.join(tempDir, "chromium-no-sandbox.sh");
  const script = [
    "#!/bin/sh",
    `exec ${quoteShellArg(executable)} --no-sandbox "$@"`,
    "",
  ].join("\n");
  await writeFile(wrapperPath, script, "utf8");
  await chmod(wrapperPath, 0o755);
  return wrapperPath;
}

test("headless render exports full PNG with no session and cleans up temp profiles", async ({
  browser,
  createWorkspace,
}) => {
  const ws = await createWorkspace({
    initialContent: buildReferenceScene(),
  });
  const diskBefore = await snapshotDisk(ws.filePath);
  const browserPath = await resolveHeadlessBrowserPath(ws.tempDir);

  const outPng = path.join(ws.tempDir, "no-session.png");
  const report = await runRenderJSON(ws.run, [ws.filePath], outPng, "png", {
    browserPath,
  });

  const png = await inspectPngOnBlankPage(browser, outPng);
  expect(png.width).toBe(report.width);
  expect(png.height).toBe(report.height);
  expect(png.all.red).toBeGreaterThan(1_000);
  expect(png.all.blue).toBeGreaterThan(1_000);
  expect(png.all.green).toBeGreaterThan(1_000);
  expect(png.corners.white).toBe(png.corners.total);

  expect(await ws.isRegistered()).toBe(false);
  expect(await remainingHeadlessProfiles(ws.tempDir)).toEqual([]);
  expect(await snapshotDisk(ws.filePath)).toEqual(diskBefore);
});

test("headless render falls back on zero-tab session SVG without altering session or leaving temp profiles", async ({
  browser,
  createWorkspace,
}) => {
  const ws = await createWorkspace({
    initialContent: buildReferenceScene(),
  });
  const session = await ws.openDetached();
  const healthBefore = await ws.probeHealth(session.authURL);
  expect(healthBefore.tabs).toBe(0);
  const diskBefore = await snapshotDisk(ws.filePath);

  const browserPath = await resolveHeadlessBrowserPath(ws.tempDir);

  const outSvg = path.join(ws.tempDir, "zero-tab-box.svg");
  const report = await runRenderJSON(
    ws.run,
    [ws.filePath, "--elements", "box", "--background", "transparent"],
    outSvg,
    "svg",
    { browserPath },
  );

  const svg = await inspectSvgOnBlankPage(browser, outSvg);
  expect(svg.width).toBe(report.width);
  expect(svg.height).toBe(report.height);
  expect(svg.textContent).toContain("Hi");
  expect(svg.all.blue).toBeGreaterThan(1_000);
  expect(svg.all.red).toBe(0);
  expect(svg.all.green).toBe(0);
  expect(svg.corners.transparent).toBe(svg.corners.total);

  expect(await ws.isRegistered()).toBe(true);
  const descriptorEntries = (
    await readdir(path.join(ws.cacheDir, "sessions"))
  ).filter((name) => name.endsWith(".json"));
  expect(descriptorEntries).toHaveLength(1);

  const healthAfter = await ws.probeHealth(session.authURL);
  expect(healthAfter).toEqual(healthBefore);

  expect(await remainingHeadlessProfiles(ws.tempDir)).toEqual([]);
  expect(await snapshotDisk(ws.filePath)).toEqual(diskBefore);
});

test("headless render with nonexistent EXCALY_BROWSER exits 1 and preserves output and source", async ({
  createWorkspace,
}) => {
  const ws = await createWorkspace({
    initialContent: buildReferenceScene(),
  });
  const diskBefore = await snapshotDisk(ws.filePath);

  const outPng = path.join(ws.tempDir, "existing-headless.png");
  const sentinel = Buffer.from("EXISTING_HEADLESS_SENTINEL");
  await writeFile(outPng, sentinel);

  const missingBrowser = path.join(ws.tempDir, "nonexistent-chromium");
  expect(path.isAbsolute(missingBrowser)).toBe(true);

  const res = await ws.run(["render", ws.filePath, "-o", outPng, "--json"], {
    browserPath: missingBrowser,
  });
  expect(res.code).toBe(1);
  expect(res.stdout).toBe("");
  expect(res.stderr).toContain("EXCALY_BROWSER");

  expect((await readFile(outPng)).equals(sentinel)).toBe(true);
  expect(await ws.isRegistered()).toBe(false);
  expect(await remainingHeadlessProfiles(ws.tempDir)).toEqual([]);
  expect(await snapshotDisk(ws.filePath)).toEqual(diskBefore);
});

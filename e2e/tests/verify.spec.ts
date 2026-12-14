import { access, readdir, realpath } from "node:fs/promises";
import * as path from "node:path";
import { expect, test } from "./fixtures";
import { makeRectangleElement, makeScene, makeTextElement } from "./helpers";

interface VerifyReport {
  diagnostics: Array<{
    severity: string;
    rule: string;
    elementIds: string[];
    message: string;
    hint: string;
  }>;
}

async function exists(targetPath: string): Promise<boolean> {
  try {
    await access(targetPath);
    return true;
  } catch {
    return false;
  }
}

test("verify reports clean scene identically from file and stdin", async ({
  createWorkspace,
}) => {
  const cleanScene = makeScene({
    elements: [
      makeRectangleElement("rect-1", { index: "a0" }),
      makeTextElement("text-1", "clean", { x: 120, y: 150, index: "a1" }),
    ],
  });
  const ws = await createWorkspace({ initialContent: cleanScene });

  const fileRes = await ws.run(["verify", ws.filePath, "--json"]);
  expect(fileRes.code).toBe(0);
  expect(fileRes.stderr).toBe("");
  const fileReport = JSON.parse(fileRes.stdout) as VerifyReport;
  expect(fileReport).toEqual({ diagnostics: [] });

  await ws.writeDiskAtomic("{invalid json on disk");

  const stdinRes = await ws.run(["verify", "-", "--json"], {
    stdin: cleanScene,
  });
  expect(stdinRes.code).toBe(0);
  expect(stdinRes.stderr).toBe("");
  expect(stdinRes.stdout).toBe(fileRes.stdout);

  expect(await exists(ws.cacheDir)).toBe(false);
  expect((await readdir(ws.dir)).sort()).toEqual([".tmp", "scene.excalidraw"]);
});

test("verify reports duplicate-id identically from file and stdin with distinct ordered indices", async ({
  createWorkspace,
}) => {
  const duplicateId = "dup-rect";
  const dupScene = makeScene({
    elements: [
      makeRectangleElement(duplicateId, { x: 100, y: 100, index: "a0" }),
      makeRectangleElement(duplicateId, { x: 320, y: 100, index: "a1" }),
    ],
  });
  const ws = await createWorkspace({ initialContent: dupScene });

  const fileRes = await ws.run(["verify", ws.filePath, "--json"]);
  expect(fileRes.code).toBe(1);
  expect(fileRes.stderr).toBe("");
  const fileReport = JSON.parse(fileRes.stdout) as VerifyReport;
  expect(fileReport.diagnostics).toHaveLength(1);
  expect(fileReport.diagnostics[0]).toMatchObject({
    severity: "error",
    rule: "duplicate-id",
    elementIds: [duplicateId],
  });

  await ws.writeDiskAtomic(
    makeScene({
      elements: [makeRectangleElement("different-clean", { index: "a0" })],
    }),
  );

  const stdinRes = await ws.run(["verify", "-", "--json"], {
    stdin: dupScene,
  });
  expect(stdinRes.code).toBe(1);
  expect(stdinRes.stderr).toBe("");
  expect(stdinRes.stdout).toBe(fileRes.stdout);

  expect(await exists(ws.cacheDir)).toBe(false);
  expect((await readdir(ws.dir)).sort()).toEqual([".tmp", "scene.excalidraw"]);
});

test("verify exits 2 on missing path without creating files or registrations", async ({
  createWorkspace,
}) => {
  const ws = await createWorkspace();
  const expectedResolvedPath = path.join(
    await realpath(ws.dir),
    path.basename(ws.filePath),
  );

  const res = await ws.run(["verify", ws.filePath, "--json"]);
  expect(res.code).toBe(2);
  expect(res.stdout).toBe("");
  expect(res.stderr).toContain(expectedResolvedPath);

  expect(await exists(ws.filePath)).toBe(false);
  expect(await exists(ws.cacheDir)).toBe(false);
  expect(await readdir(ws.dir)).toEqual([".tmp"]);
});

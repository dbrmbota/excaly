import { expect, test } from "./fixtures";
import { makeScene } from "./helpers";
import { canonicalPath, isSameSessionIdentity } from "./workspace";

test("detached session lifecycle: open, reuse, health at zero tabs, close, idempotent second close", async ({
  createWorkspace,
}) => {
  const ws = await createWorkspace({
    initialContent: makeScene({ elements: [] }),
  });
  const expectedFile = await canonicalPath(ws.filePath);

  const first = await ws.openDetached();
  expect(await ws.isRegistered()).toBe(true);

  const health1 = await ws.probeHealth(first.authURL);
  expect(health1).toEqual({
    status: "ok",
    filePath: expectedFile,
    revision: 1,
    tabs: 0,
  });

  const second = await ws.openDetached();
  expect(isSameSessionIdentity(first.authURL, second.authURL)).toBe(true);
  const health2 = await ws.probeHealth(second.authURL);
  expect(health2).toEqual(health1);

  const close1 = await ws.run(["close", ws.filePath]);
  expect(close1.code).toBe(0);
  expect(close1.stderr).toBe("");

  await expect(ws.probeHealth(first.authURL, 500)).rejects.toThrow();
  expect(await ws.isRegistered()).toBe(false);

  const close2 = await ws.run(["close", ws.filePath]);
  expect(close2.code).toBe(0);
  expect(close2.stderr).toBe("");
  expect(await ws.isRegistered()).toBe(false);
});

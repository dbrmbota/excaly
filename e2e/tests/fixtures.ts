import type { ChildProcess } from "node:child_process";
import { spawn } from "node:child_process";
import { randomUUID } from "node:crypto";
import { constants as fsConstants } from "node:fs";
import { access, mkdtemp, rename, rm, writeFile } from "node:fs/promises";
import * as os from "node:os";
import * as path from "node:path";
import type { BrowserContext } from "@playwright/test";
import { test as base, expect } from "@playwright/test";

export { expect };

export interface StartExcalyOptions {
  readonly initialContent?: string;
  readonly debounceMs?: number;
}

export interface ExcalyInstance {
  readonly authURL: string;
  readonly baseURL: string;
  readonly filePath: string;
  readonly dir: string;
  writeDiskAtomic(content: string): Promise<void>;
  stop(): Promise<void>;
}

interface Launched {
  readonly instance: ExcalyInstance;
  stop(): Promise<void>;
  stderrText(): string;
}

const AUTH_URL_PATTERN =
  /^http:\/\/127\.0\.0\.1:(\d+)\/\?token=[A-Za-z0-9_-]+$/;

function resolveBinaryPath(): string {
  return (
    process.env.EXCALY_BIN ?? path.resolve(import.meta.dirname, "../../excaly")
  );
}

async function assertExecutable(binaryPath: string): Promise<void> {
  try {
    await access(binaryPath, fsConstants.X_OK);
  } catch {
    throw new Error(
      `excaly binary is not executable at ${binaryPath}; run \`just build\` or set EXCALY_BIN`,
    );
  }
}

async function waitForAuthURL(
  child: ChildProcess,
  stderrText: () => string,
): Promise<string> {
  return new Promise<string>((resolve, reject) => {
    let buffer = "";
    const timer = setTimeout(() => {
      cleanup();
      reject(
        new Error(
          `timed out waiting for excaly auth URL; stderr: ${stderrText()}`,
        ),
      );
    }, 10_000);
    const onData = (chunk: Buffer): void => {
      buffer += chunk.toString("utf8");
      let newline = buffer.indexOf("\n");
      while (newline !== -1) {
        const line = buffer.slice(0, newline).trim();
        buffer = buffer.slice(newline + 1);
        if (AUTH_URL_PATTERN.test(line)) {
          cleanup();
          resolve(line);
          return;
        }
        newline = buffer.indexOf("\n");
      }
    };
    const onExit = (code: number | null): void => {
      cleanup();
      reject(
        new Error(
          `excaly exited (${code}) before auth URL; stderr: ${stderrText()}`,
        ),
      );
    };
    const cleanup = (): void => {
      clearTimeout(timer);
      child.stdout?.off("data", onData);
      child.off("exit", onExit);
    };
    child.stdout?.on("data", onData);
    child.once("exit", onExit);
  });
}

async function launch(
  context: BrowserContext,
  opts: StartExcalyOptions = {},
): Promise<Launched> {
  const binaryPath = resolveBinaryPath();
  await assertExecutable(binaryPath);
  const dir = await mkdtemp(path.join(os.tmpdir(), "excaly-e2e-"));
  const filePath = path.join(dir, "scene.excalidraw");
  if (opts.initialContent !== undefined) {
    await writeFile(filePath, opts.initialContent, "utf8");
  }
  const env: NodeJS.ProcessEnv = { ...process.env };
  if (opts.debounceMs === undefined) {
    delete env.EXCALY_TEST_SAVE_DEBOUNCE_MS;
  } else {
    env.EXCALY_TEST_SAVE_DEBOUNCE_MS = String(opts.debounceMs);
  }
  env.EXCALY_CACHE_DIR = path.join(dir, ".cache");
  const child = spawn(
    binaryPath,
    ["open", filePath, "--no-open", "--port", "0"],
    { env, stdio: ["ignore", "pipe", "pipe"] },
  );
  let stderr = "";
  child.stderr?.on("data", (chunk: Buffer) => {
    stderr += chunk.toString("utf8");
  });
  const exited = new Promise<number | null>((resolve) => {
    child.once("exit", (code) => resolve(code));
  });
  let stopped = false;
  const stop = async (): Promise<void> => {
    if (stopped) {
      return;
    }
    stopped = true;
    if (child.exitCode === null) {
      child.kill("SIGTERM");
      const graceful = await Promise.race([
        exited.then(() => true),
        new Promise<boolean>((resolve) =>
          setTimeout(() => resolve(false), 5_000),
        ),
      ]);
      if (!graceful) {
        child.kill("SIGKILL");
        await exited;
      }
    }
    await rm(dir, { recursive: true, force: true });
  };
  try {
    const authURL = await waitForAuthURL(child, () => stderr);
    await context.grantPermissions(["clipboard-read", "clipboard-write"], {
      origin: new URL(authURL).origin,
    });
    const baseURL = authURL.slice(0, authURL.indexOf("?"));
    const instance: ExcalyInstance = {
      authURL,
      baseURL,
      filePath,
      dir,
      async writeDiskAtomic(content: string): Promise<void> {
        const tmpPath = path.join(dir, `.excaly-tmp-e2e-${randomUUID()}`);
        await writeFile(tmpPath, content, "utf8");
        await rename(tmpPath, filePath);
      },
      stop,
    };
    return { instance, stop, stderrText: () => stderr };
  } catch (error) {
    await stop();
    throw error;
  }
}

interface ExcalyFixtures {
  startExcaly: (opts?: StartExcalyOptions) => Promise<ExcalyInstance>;
}

export const test = base.extend<ExcalyFixtures>({
  startExcaly: async ({ context }, use, testInfo) => {
    const launched: Launched[] = [];
    const start = async (
      opts?: StartExcalyOptions,
    ): Promise<ExcalyInstance> => {
      const entry = await launch(context, opts);
      launched.push(entry);
      return entry.instance;
    };
    await use(start);
    for (const entry of [...launched].reverse()) {
      const failed = testInfo.status !== testInfo.expectedStatus;
      await entry.stop();
      if (failed) {
        await testInfo.attach("excaly-stderr", {
          body: entry.stderrText(),
          contentType: "text/plain",
        });
      }
    }
  },
});

import type { ChildProcess } from "node:child_process";
import { spawn } from "node:child_process";
import type { BrowserContext } from "@playwright/test";
import { test as base, expect } from "@playwright/test";
import {
  assertExecutable,
  buildChildEnv,
  createWorkspace,
  type RunOptions,
  type RunResult,
  resolveBinaryPath,
  terminateProcess,
  type Workspace,
  type WorkspaceOptions,
} from "./workspace";

export type { RunOptions, RunResult, Workspace, WorkspaceOptions };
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
  readonly cacheDir: string;
  readonly tempDir: string;
  writeDiskAtomic(content: string): Promise<void>;
  run(args: readonly string[], options?: RunOptions): Promise<RunResult>;
  stop(): Promise<void>;
}

interface Launched {
  stop(): Promise<void>;
  stderrText(): string;
}

const AUTH_URL_PATTERN =
  /^http:\/\/127\.0\.0\.1:(\d+)\/\?token=[A-Za-z0-9_-]+$/;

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
    const onError = (err: Error): void => {
      cleanup();
      reject(
        new Error(
          `excaly spawn error (${err.message}); stderr: ${stderrText()}`,
        ),
      );
    };
    const cleanup = (): void => {
      clearTimeout(timer);
      child.stdout?.off("data", onData);
      child.off("exit", onExit);
      child.off("error", onError);
    };
    child.stdout?.on("data", onData);
    child.once("exit", onExit);
    child.once("error", onError);
  });
}

async function launch(
  context: BrowserContext,
  createWs: (opts?: WorkspaceOptions) => Promise<Workspace>,
  registerCleanup: (entry: Launched) => void,
  opts: StartExcalyOptions = {},
): Promise<ExcalyInstance> {
  const binaryPath = resolveBinaryPath();
  await assertExecutable(binaryPath);
  const ws = await createWs({ initialContent: opts.initialContent });
  const env = buildChildEnv({
    cacheDir: ws.cacheDir,
    tempDir: ws.tempDir,
    debounceMs: opts.debounceMs,
  });
  const child = spawn(
    binaryPath,
    ["open", ws.filePath, "--no-open", "--port", "0"],
    { env, stdio: ["ignore", "pipe", "pipe"] },
  );
  let stderr = "";
  child.stderr?.on("data", (chunk: Buffer) => {
    stderr += chunk.toString("utf8");
  });
  const exited = new Promise<void>((resolve) => {
    child.once("exit", () => resolve());
    child.once("error", () => resolve());
  });
  let stopPromise: Promise<void> | null = null;
  const stop = (): Promise<void> => {
    if (stopPromise !== null) {
      return stopPromise;
    }
    stopPromise = (async () => {
      const errors: unknown[] = [];
      try {
        await terminateProcess(child, exited, 5_000);
      } catch (err: unknown) {
        errors.push(err);
      }
      try {
        await ws.close();
      } catch (err: unknown) {
        errors.push(err);
      }
      if (errors.length === 1) {
        throw errors[0];
      }
      if (errors.length > 1) {
        throw new AggregateError(errors, "failed to stop excaly");
      }
    })();
    return stopPromise;
  };
  registerCleanup({ stop, stderrText: () => stderr });

  try {
    const authURL = await waitForAuthURL(child, () => stderr);
    await context.grantPermissions(["clipboard-read", "clipboard-write"], {
      origin: new URL(authURL).origin,
    });
    const baseURL = authURL.slice(0, authURL.indexOf("?"));
    return {
      authURL,
      baseURL,
      filePath: ws.filePath,
      dir: ws.dir,
      cacheDir: ws.cacheDir,
      tempDir: ws.tempDir,
      writeDiskAtomic: ws.writeDiskAtomic,
      run: ws.run,
      stop,
    };
  } catch (error) {
    await stop();
    throw error;
  }
}

interface ExcalyFixtures {
  createWorkspace: (opts?: WorkspaceOptions) => Promise<Workspace>;
  startExcaly: (opts?: StartExcalyOptions) => Promise<ExcalyInstance>;
}

function throwCleanupError(
  useFailed: boolean,
  useError: unknown,
  cleanupErrors: unknown[],
  message: string,
): void {
  if (useFailed) {
    if (cleanupErrors.length > 0) {
      throw new AggregateError([useError, ...cleanupErrors], message);
    }
    throw useError;
  }
  if (cleanupErrors.length === 1) {
    throw cleanupErrors[0];
  }
  if (cleanupErrors.length > 1) {
    throw new AggregateError(cleanupErrors, message);
  }
}

export const test = base.extend<ExcalyFixtures>({
  // Playwright inspects fixture parameter destructuring at runtime; {} is required when no fixtures are requested.
  // biome-ignore lint/correctness/noEmptyPattern: Playwright fixture signature requires an object destructuring pattern
  createWorkspace: async ({}, use) => {
    const workspaces: Workspace[] = [];
    const factory = async (opts?: WorkspaceOptions): Promise<Workspace> => {
      const ws = await createWorkspace(opts);
      workspaces.push(ws);
      return ws;
    };
    let useFailed = false;
    let useError: unknown;
    try {
      await use(factory);
    } catch (err: unknown) {
      useFailed = true;
      useError = err;
    }
    const cleanupErrors: unknown[] = [];
    for (const ws of [...workspaces].reverse()) {
      try {
        await ws.close();
      } catch (err: unknown) {
        cleanupErrors.push(err);
      }
    }
    throwCleanupError(
      useFailed,
      useError,
      cleanupErrors,
      "failed to clean up workspaces",
    );
  },
  startExcaly: async (
    { context, createWorkspace: createWs },
    use,
    testInfo,
  ) => {
    const launched: Launched[] = [];
    const start = async (
      opts?: StartExcalyOptions,
    ): Promise<ExcalyInstance> => {
      return launch(
        context,
        createWs,
        (entry) => {
          launched.push(entry);
        },
        opts,
      );
    };
    let useFailed = false;
    let useError: unknown;
    try {
      await use(start);
    } catch (err: unknown) {
      useFailed = true;
      useError = err;
    }
    const cleanupErrors: unknown[] = [];
    const failed = useFailed || testInfo.status !== testInfo.expectedStatus;
    for (const entry of [...launched].reverse()) {
      try {
        await entry.stop();
      } catch (err: unknown) {
        cleanupErrors.push(err);
      }
      if (failed) {
        try {
          await testInfo.attach("excaly-stderr", {
            body: entry.stderrText(),
            contentType: "text/plain",
          });
        } catch (err: unknown) {
          cleanupErrors.push(err);
        }
      }
    }
    throwCleanupError(
      useFailed,
      useError,
      cleanupErrors,
      "failed to clean up excaly instances",
    );
  },
});

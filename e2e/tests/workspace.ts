import type { ChildProcess } from "node:child_process";
import { spawn } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import { constants as fsConstants } from "node:fs";
import {
  access,
  mkdir,
  mkdtemp,
  readdir,
  readFile,
  realpath,
  rename,
  rm,
  stat,
  writeFile,
} from "node:fs/promises";
import * as http from "node:http";
import * as os from "node:os";
import * as path from "node:path";

const DEFAULT_SHORT_TIMEOUT_MS = 10_000;
const DEFAULT_RENDER_TIMEOUT_MS = 20_000;
const DEFAULT_HEALTH_TIMEOUT_MS = 2_000;
const KILL_GRACE_MS = 2_000;
const DETACHED_CLOSE_TIMEOUT_MS = 5_000;
const DETACHED_CLOSE_ATTEMPTS = 3;
const DETACHED_CLOSE_RETRY_DELAY_MS = 100;

const AUTH_URL_PATTERN =
  /^http:\/\/127\.0\.0\.1:(\d+)\/\?token=([A-Za-z0-9_-]+)$/;

export interface WorkspaceOptions {
  readonly initialContent?: string;
}

export interface RunOptions {
  readonly stdin?: string;
  readonly browserPath?: string;
  readonly timeoutMs?: number;
}

export interface RunResult {
  readonly code: number;
  readonly stdout: string;
  readonly stderr: string;
}

export interface DetachedSession {
  readonly authURL: string;
  readonly baseURL: string;
}

export interface HealthStatus {
  readonly status: string;
  readonly filePath: string;
  readonly revision: number;
  readonly tabs: number;
}

export interface Workspace {
  readonly dir: string;
  readonly filePath: string;
  readonly cacheDir: string;
  readonly tempDir: string;
  writeDiskAtomic(content: string): Promise<void>;
  run(args: readonly string[], options?: RunOptions): Promise<RunResult>;
  openDetached(): Promise<DetachedSession>;
  probeHealth(authURL: string, timeoutMs?: number): Promise<HealthStatus>;
  isRegistered(): Promise<boolean>;
  close(): Promise<void>;
}

interface ParsedAuthURL {
  readonly baseURL: string;
  readonly port: number;
  readonly token: string;
}

export function resolveBinaryPath(): string {
  return (
    process.env.EXCALY_BIN ?? path.resolve(import.meta.dirname, "../../excaly")
  );
}

export async function assertExecutable(binaryPath: string): Promise<void> {
  try {
    await access(binaryPath, fsConstants.X_OK);
  } catch {
    throw new Error(
      `excaly binary is not executable at ${binaryPath}; run \`just build\` or set EXCALY_BIN`,
    );
  }
}

export function buildChildEnv(options: {
  readonly cacheDir: string;
  readonly tempDir: string;
  readonly debounceMs?: number;
  readonly browserPath?: string;
}): NodeJS.ProcessEnv {
  const env: NodeJS.ProcessEnv = { ...process.env };
  delete env.BROWSER;
  delete env.EXCALY_BROWSER;
  delete env.EXCALY_DETACH_CHILD;
  delete env.EXCALY_TEST_SAVE_DEBOUNCE_MS;

  env.EXCALY_CACHE_DIR = options.cacheDir;
  env.TMPDIR = options.tempDir;

  if (options.debounceMs !== undefined) {
    env.EXCALY_TEST_SAVE_DEBOUNCE_MS = String(options.debounceMs);
  }
  if (options.browserPath !== undefined) {
    env.EXCALY_BROWSER = options.browserPath;
  }
  return env;
}

export async function terminateProcess(
  child: ChildProcess,
  exited: Promise<unknown>,
  sigtermGraceMs = KILL_GRACE_MS,
): Promise<void> {
  if (
    child.pid !== undefined &&
    child.exitCode === null &&
    child.signalCode === null
  ) {
    child.kill("SIGTERM");
    const graceful = await Promise.race([
      exited.then(() => true),
      new Promise<boolean>((resolve) =>
        setTimeout(() => resolve(false), sigtermGraceMs),
      ),
    ]);
    if (!graceful && child.exitCode === null && child.signalCode === null) {
      child.kill("SIGKILL");
    }
  }
  await exited;
}

export async function canonicalPath(targetPath: string): Promise<string> {
  try {
    return await realpath(targetPath);
  } catch (err: unknown) {
    const code =
      err instanceof Error && "code" in err
        ? (err as NodeJS.ErrnoException).code
        : undefined;
    if (code === "ENOENT") {
      const parent = await realpath(path.dirname(targetPath));
      return path.join(parent, path.basename(targetPath));
    }
    throw err;
  }
}

export function parseAuthURL(authURL: string): ParsedAuthURL {
  const match = AUTH_URL_PATTERN.exec(authURL);
  if (match === null) {
    throw new Error("invalid loopback auth URL");
  }
  const port = Number(match[1]);
  const token = match[2];
  if (!Number.isInteger(port) || port < 1 || port > 65535) {
    throw new Error("invalid loopback auth URL port");
  }
  const parsed = new URL(authURL);
  if (
    parsed.protocol !== "http:" ||
    parsed.hostname !== "127.0.0.1" ||
    parsed.pathname !== "/" ||
    parsed.searchParams.get("token") !== token
  ) {
    throw new Error("invalid loopback auth URL");
  }
  return {
    baseURL: `http://127.0.0.1:${port}/`,
    port,
    token,
  };
}

export function isSameSessionIdentity(
  firstAuthURL: string,
  secondAuthURL: string,
): boolean {
  const first = parseAuthURL(firstAuthURL);
  const second = parseAuthURL(secondAuthURL);
  return first.port === second.port && first.token === second.token;
}

export async function probeHealth(
  authURL: string,
  expectedFilePath?: string,
  timeoutMs = DEFAULT_HEALTH_TIMEOUT_MS,
): Promise<HealthStatus> {
  const { port, token } = parseAuthURL(authURL);
  const body = await new Promise<string>((resolve, reject) => {
    let settled = false;
    const finishError = (err: Error): void => {
      if (settled) {
        return;
      }
      settled = true;
      clearTimeout(timer);
      reject(err);
    };

    const req = http.request(
      {
        hostname: "127.0.0.1",
        port,
        path: "/api/health",
        method: "GET",
        agent: false,
        headers: {
          Authorization: `Bearer ${token}`,
          Accept: "application/json",
        },
      },
      (res) => {
        const status = res.statusCode ?? 0;
        const chunks: Buffer[] = [];
        res.on("data", (chunk: Buffer) => chunks.push(chunk));
        res.on("error", (err) => {
          finishError(new Error(`health probe response error: ${err.message}`));
        });
        res.on("end", () => {
          if (settled) {
            return;
          }
          settled = true;
          clearTimeout(timer);
          if (status >= 300 && status < 400) {
            reject(
              new Error(`health probe unexpected redirect: HTTP ${status}`),
            );
            return;
          }
          if (status !== 200) {
            reject(new Error(`health probe failed: HTTP ${status}`));
            return;
          }
          resolve(Buffer.concat(chunks).toString("utf8"));
        });
      },
    );

    const timer = setTimeout(() => {
      const err = new Error(`health probe timed out after ${timeoutMs}ms`);
      req.destroy(err);
      finishError(err);
    }, timeoutMs);

    req.on("error", (err) => {
      finishError(new Error(`health probe failed: ${err.message}`));
    });
    req.end();
  });

  const parsed = JSON.parse(body) as Partial<HealthStatus>;
  if (
    typeof parsed.status !== "string" ||
    typeof parsed.filePath !== "string" ||
    typeof parsed.revision !== "number" ||
    !Number.isInteger(parsed.revision) ||
    typeof parsed.tabs !== "number" ||
    !Number.isInteger(parsed.tabs)
  ) {
    throw new Error("health probe returned malformed payload");
  }
  if (parsed.status !== "ok") {
    throw new Error(`health probe returned non-ok status: ${parsed.status}`);
  }
  if (expectedFilePath !== undefined) {
    const expectedCanonical = await canonicalPath(expectedFilePath);
    if (parsed.filePath !== expectedCanonical) {
      throw new Error("health probe filePath does not match workspace file");
    }
  }
  return {
    status: parsed.status,
    filePath: parsed.filePath,
    revision: parsed.revision,
    tabs: parsed.tabs,
  };
}

export async function isSessionRegistered(
  cacheDir: string,
  filePath?: string,
): Promise<boolean> {
  const sessionsDir = path.join(cacheDir, "sessions");
  let entries: string[];
  try {
    entries = await readdir(sessionsDir);
  } catch (err: unknown) {
    const code =
      err instanceof Error && "code" in err
        ? (err as NodeJS.ErrnoException).code
        : undefined;
    if (code === "ENOENT") {
      return false;
    }
    throw err;
  }

  const descriptorFiles = entries.filter((name) => name.endsWith(".json"));
  if (descriptorFiles.length === 0) {
    return false;
  }

  if (filePath !== undefined) {
    const canonical = await canonicalPath(filePath);
    const hash = createHash("sha256").update(canonical).digest("hex");
    const targetName = `${hash}.json`;
    if (!descriptorFiles.includes(targetName)) {
      return false;
    }
    const targetPath = path.join(sessionsDir, targetName);
    const info = await stat(targetPath);
    if (info.size === 0) {
      return false;
    }
    const raw = await readFile(targetPath, "utf8");
    return raw.trim().length > 0;
  }

  for (const name of descriptorFiles) {
    const fullPath = path.join(sessionsDir, name);
    const info = await stat(fullPath);
    if (info.size === 0) {
      continue;
    }
    const raw = await readFile(fullPath, "utf8");
    if (raw.trim().length > 0) {
      return true;
    }
  }
  return false;
}

function defaultRunTimeoutMs(args: readonly string[]): number {
  return args[0] === "render"
    ? DEFAULT_RENDER_TIMEOUT_MS
    : DEFAULT_SHORT_TIMEOUT_MS;
}

function delay(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

export async function createWorkspace(
  options: WorkspaceOptions = {},
): Promise<Workspace> {
  const dir = await mkdtemp(path.join(os.tmpdir(), "excaly-e2e-"));
  const filePath = path.join(dir, "scene.excalidraw");
  const cacheDir = path.join(dir, ".cache");
  const tempDir = path.join(dir, ".tmp");

  try {
    await mkdir(tempDir, { recursive: true });
    if (options.initialContent !== undefined) {
      await writeFile(filePath, options.initialContent, "utf8");
    }
  } catch (error) {
    await rm(dir, { recursive: true, force: true });
    throw error;
  }

  let closed = false;
  let detachedOwned = false;
  let closePromise: Promise<void> | null = null;
  const activeRuns = new Set<{ settle: () => Promise<void> }>();

  const writeDiskAtomic = async (content: string): Promise<void> => {
    const tmpPath = path.join(dir, `.excaly-tmp-e2e-${randomUUID()}`);
    await writeFile(tmpPath, content, "utf8");
    await rename(tmpPath, filePath);
  };

  const execCli = async (
    args: readonly string[],
    runOptions: RunOptions = {},
    allowDuringClose = false,
  ): Promise<RunResult> => {
    if (closed && !allowDuringClose) {
      throw new Error("workspace is closed");
    }
    const binaryPath = resolveBinaryPath();
    await assertExecutable(binaryPath);
    if (closed && !allowDuringClose) {
      throw new Error("workspace is closed");
    }

    const timeoutMs = runOptions.timeoutMs ?? defaultRunTimeoutMs(args);
    const env = buildChildEnv({
      cacheDir,
      tempDir,
      browserPath: runOptions.browserPath,
    });
    const commandLabel = args[0] ?? "excaly";

    return new Promise<RunResult>((resolve, reject) => {
      const child = spawn(binaryPath, [...args], {
        env,
        stdio: ["pipe", "pipe", "pipe"],
      });
      const stdoutChunks: Buffer[] = [];
      const stderrChunks: Buffer[] = [];
      let settled = false;
      let timedOut = false;
      let aborted = false;

      let resolveDone!: () => void;
      const done = new Promise<void>((r) => {
        resolveDone = r;
      });

      const activeEntry = {
        settle: async (): Promise<void> => {
          aborted = true;
          clearTimeout(timer);
          await terminateProcess(child, done, KILL_GRACE_MS);
        },
      };
      if (!allowDuringClose) {
        activeRuns.add(activeEntry);
      }

      const timer = setTimeout(() => {
        timedOut = true;
        void terminateProcess(child, done, KILL_GRACE_MS);
      }, timeoutMs);

      const finish = (): void => {
        clearTimeout(timer);
        activeRuns.delete(activeEntry);
        resolveDone();
      };

      child.stdout.on("data", (chunk: Buffer) => {
        stdoutChunks.push(chunk);
      });
      child.stderr.on("data", (chunk: Buffer) => {
        stderrChunks.push(chunk);
      });
      child.stdin.on("error", () => {
        // Ignore EPIPE if the child exits before consuming stdin.
      });
      if (runOptions.stdin !== undefined) {
        child.stdin.end(runOptions.stdin, "utf8");
      } else {
        child.stdin.end();
      }

      child.once("error", (err) => {
        finish();
        if (settled) {
          return;
        }
        settled = true;
        reject(
          new Error(`failed to spawn excaly ${commandLabel}: ${err.message}`, {
            cause: err,
          }),
        );
      });

      child.once("close", (code, signal) => {
        finish();
        if (settled) {
          return;
        }
        settled = true;
        const stdout = Buffer.concat(stdoutChunks).toString("utf8");
        const stderr = Buffer.concat(stderrChunks).toString("utf8");
        if (timedOut) {
          reject(
            new Error(
              `excaly ${commandLabel} timed out after ${timeoutMs}ms; stderr: ${stderr}`,
            ),
          );
          return;
        }
        if (aborted) {
          reject(
            new Error(
              `excaly ${commandLabel} aborted during workspace cleanup; stderr: ${stderr}`,
            ),
          );
          return;
        }
        if (signal !== null) {
          reject(
            new Error(
              `excaly ${commandLabel} exited with signal ${signal}; stderr: ${stderr}`,
            ),
          );
          return;
        }
        if (code === null) {
          reject(
            new Error(
              `excaly ${commandLabel} exited without code or signal; stderr: ${stderr}`,
            ),
          );
          return;
        }
        resolve({ code, stdout, stderr });
      });
    });
  };

  const run = (
    args: readonly string[],
    runOptions: RunOptions = {},
  ): Promise<RunResult> => execCli(args, runOptions, false);

  const openDetached = async (): Promise<DetachedSession> => {
    if (closed) {
      throw new Error("workspace is closed");
    }
    detachedOwned = true;
    const res = await execCli(
      ["open", filePath, "--detach", "--no-open", "--port", "0"],
      {},
      false,
    );
    if (res.code !== 0) {
      throw new Error(
        `excaly open --detach failed with exit ${res.code}; stderr: ${res.stderr}`,
      );
    }
    if (res.stderr !== "") {
      throw new Error(
        `excaly open --detach wrote unexpected stderr: ${res.stderr}`,
      );
    }
    const lines = res.stdout
      .trimEnd()
      .split(/\r?\n/)
      .filter((line) => line.length > 0);
    if (lines.length !== 1) {
      throw new Error(
        `excaly open --detach returned ${lines.length} stdout lines; expected 1`,
      );
    }
    const authURL = lines[0];
    const parsed = parseAuthURL(authURL);
    return {
      authURL,
      baseURL: parsed.baseURL,
    };
  };

  const closeDetachedWithRetries = async (): Promise<void> => {
    let lastError: unknown;
    for (let attempt = 1; attempt <= DETACHED_CLOSE_ATTEMPTS; attempt++) {
      try {
        const res = await execCli(
          ["close", filePath],
          { timeoutMs: DETACHED_CLOSE_TIMEOUT_MS },
          true,
        );
        if (res.code === 0) {
          return;
        }
        lastError = new Error(
          `detached close exited ${res.code} (attempt ${attempt}); stderr: ${res.stderr}`,
        );
      } catch (err: unknown) {
        lastError = err;
      }
      if (attempt < DETACHED_CLOSE_ATTEMPTS) {
        await delay(DETACHED_CLOSE_RETRY_DELAY_MS);
      }
    }
    throw lastError;
  };

  const close = (): Promise<void> => {
    if (closePromise !== null) {
      return closePromise;
    }
    closed = true;
    closePromise = (async () => {
      const errors: unknown[] = [];
      await Promise.allSettled(
        [...activeRuns].map((entry) =>
          entry.settle().catch((err: unknown) => {
            errors.push(err);
          }),
        ),
      );
      if (detachedOwned) {
        try {
          await closeDetachedWithRetries();
        } catch (err: unknown) {
          errors.push(err);
        }
      }
      try {
        await rm(dir, { recursive: true, force: true });
      } catch (err: unknown) {
        errors.push(err);
      }
      if (errors.length === 1) {
        throw errors[0];
      }
      if (errors.length > 1) {
        throw new AggregateError(errors, "workspace cleanup failed");
      }
    })();
    return closePromise;
  };

  return {
    dir,
    filePath,
    cacheDir,
    tempDir,
    writeDiskAtomic,
    run,
    openDetached,
    probeHealth: (authURL: string, timeoutMs?: number) =>
      probeHealth(authURL, filePath, timeoutMs),
    isRegistered: () => isSessionRegistered(cacheDir, filePath),
    close,
  };
}

import {
  cpSync,
  createReadStream,
  existsSync,
  readdirSync,
  statSync,
} from "node:fs";
import { createRequire } from "node:module";
import { dirname, isAbsolute, join, relative, resolve, sep } from "node:path";
import type { Plugin } from "vite";
import { EXCALIDRAW_ASSET_PATH } from "./src/excalidrawAssets.js";

const fontRoutePrefix = `${EXCALIDRAW_ASSET_PATH}fonts/`;

export function resolveExcalidrawFontsDir(): string {
  const entry = createRequire(import.meta.url).resolve(
    "@excalidraw/excalidraw",
  );
  return join(dirname(entry), "..", "prod", "fonts");
}

export function resolveFontFilePath(
  url: string,
  fontsRootDir: string,
): string | null {
  const pathname = url.split(/[?#]/, 1)[0];
  if (!pathname.startsWith(fontRoutePrefix)) {
    return null;
  }

  let fontPath: string;
  try {
    fontPath = decodeURIComponent(pathname.slice(fontRoutePrefix.length));
  } catch {
    return null;
  }
  if (fontPath.includes("\0") || !fontPath.endsWith(".woff2")) {
    return null;
  }

  const fontsRoot = resolve(fontsRootDir);
  const filePath = resolve(fontsRoot, fontPath);
  const fromRoot = relative(fontsRoot, filePath);
  if (
    fromRoot === "" ||
    fromRoot === ".." ||
    fromRoot.startsWith(`..${sep}`) ||
    isAbsolute(fromRoot)
  ) {
    return null;
  }
  return filePath;
}

export function copyExcalidrawFonts(sourceDir: string, outDir: string): void {
  const hasFonts =
    existsSync(sourceDir) &&
    statSync(sourceDir).isDirectory() &&
    readdirSync(sourceDir, { recursive: true, encoding: "utf8" }).some(
      (entry) => entry.endsWith(".woff2"),
    );
  if (!hasFonts) {
    throw new Error(`no .woff2 fonts found in ${sourceDir}`);
  }
  cpSync(sourceDir, join(outDir, "bundle", "excalidraw", "fonts"), {
    recursive: true,
  });
}

export function excalidrawFontsPlugin(): Plugin {
  let outDir = "";
  return {
    name: "excalidraw-fonts",
    configResolved(config) {
      outDir = config.build.outDir;
    },
    configureServer(server) {
      const fontsRootDir = resolveExcalidrawFontsDir();
      server.middlewares.use((req, res, next) => {
        const url = req.url ?? "";
        if (!url.startsWith(fontRoutePrefix)) {
          next();
          return;
        }
        if (req.method !== "GET" && req.method !== "HEAD") {
          res.setHeader("Allow", "GET, HEAD");
          res.statusCode = 405;
          res.end();
          return;
        }
        const filePath = resolveFontFilePath(url, fontsRootDir);
        if (
          filePath === null ||
          !existsSync(filePath) ||
          !statSync(filePath).isFile()
        ) {
          res.statusCode = 404;
          res.end();
          return;
        }
        res.setHeader("Content-Type", "font/woff2");
        res.setHeader("X-Content-Type-Options", "nosniff");
        res.setHeader("Cache-Control", "no-cache");
        if (req.method === "HEAD") {
          res.end();
          return;
        }
        createReadStream(filePath).pipe(res);
      });
    },
    closeBundle() {
      copyExcalidrawFonts(resolveExcalidrawFontsDir(), outDir);
    },
  };
}

import { mkdirSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import type { Plugin } from "vite";
import { defineConfig } from "vitest/config";
import { excalidrawFontsPlugin } from "./excalidrawFonts.js";
import { createDevProxy } from "./proxy.js";

function preserveGitkeep(): Plugin {
  let outDir = "";
  return {
    name: "preserve-gitkeep",
    configResolved(config) {
      outDir = config.build.outDir;
    },
    closeBundle() {
      mkdirSync(outDir, { recursive: true });
      writeFileSync(join(outDir, ".gitkeep"), "");
    },
  };
}

const rootDir = dirname(fileURLToPath(import.meta.url));

export default defineConfig({
  plugins: [react(), tailwindcss(), preserveGitkeep(), excalidrawFontsPlugin()],
  resolve: {
    tsconfigPaths: true,
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    rolldownOptions: {
      input: {
        main: resolve(rootDir, "index.html"),
        render: resolve(rootDir, "render.html"),
      },
    },
  },
  server: {
    host: "127.0.0.1",
    proxy: createDevProxy(
      process.env.EXCALY_API_TARGET ?? "http://127.0.0.1:3001",
    ),
  },
  test: {
    environment: "jsdom",
    setupFiles: ["./src/test/setup.ts"],
    // Inline Excalidraw so Vite transforms its JSON imports, which Node ESM rejects.
    server: { deps: { inline: [/@excalidraw/] } },
  },
});

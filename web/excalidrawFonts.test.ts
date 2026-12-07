import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import {
  copyExcalidrawFonts,
  resolveExcalidrawFontsDir,
  resolveFontFilePath,
} from "./excalidrawFonts";

const fontsRoot = join("/srv", "excaly", "fonts");

describe("resolveFontFilePath", () => {
  it("maps a nested woff2 URL under the fonts root", () => {
    expect(
      resolveFontFilePath(
        "/bundle/excalidraw/fonts/Excalifont/test.woff2",
        fontsRoot,
      ),
    ).toBe(join(fontsRoot, "Excalifont", "test.woff2"));
  });

  it("strips the query string before mapping", () => {
    expect(
      resolveFontFilePath(
        "/bundle/excalidraw/fonts/Excalifont/test.woff2?v=2",
        fontsRoot,
      ),
    ).toBe(join(fontsRoot, "Excalifont", "test.woff2"));
  });

  it("returns null for a URL outside the fonts prefix", () => {
    expect(
      resolveFontFilePath("/bundle/other/Excalifont/test.woff2", fontsRoot),
    ).toBeNull();
  });

  it.each([
    ["dot-dot segments", "/bundle/excalidraw/fonts/../secret.woff2"],
    [
      "encoded dot-dot segments",
      "/bundle/excalidraw/fonts/%2e%2e/secret.woff2",
    ],
    ["malformed percent encoding", "/bundle/excalidraw/fonts/%E0%A4%A.woff2"],
    ["null byte", "/bundle/excalidraw/fonts/Excalifont/test%00.woff2"],
  ])("returns null for %s", (_label, url) => {
    expect(resolveFontFilePath(url, fontsRoot)).toBeNull();
  });
});

describe("copyExcalidrawFonts", () => {
  let tmp: string;

  beforeEach(() => {
    tmp = mkdtempSync(join(tmpdir(), "excaly-fonts-"));
  });

  afterEach(() => {
    rmSync(tmp, { recursive: true, force: true });
  });

  it("copies fonts recursively into bundle/excalidraw/fonts", () => {
    const sourceDir = join(tmp, "source");
    const outDir = join(tmp, "out");
    mkdirSync(join(sourceDir, "Excalifont"), { recursive: true });
    writeFileSync(join(sourceDir, "Excalifont", "a.woff2"), "a");
    writeFileSync(join(sourceDir, "b.woff2"), "b");

    copyExcalidrawFonts(sourceDir, outDir);

    const copiedDir = join(outDir, "bundle", "excalidraw", "fonts");
    expect(existsSync(join(copiedDir, "Excalifont", "a.woff2"))).toBe(true);
    expect(existsSync(join(copiedDir, "b.woff2"))).toBe(true);
  });

  it("throws naming a missing source dir", () => {
    const missingDir = join(tmp, "missing");

    expect(() => copyExcalidrawFonts(missingDir, join(tmp, "out"))).toThrow(
      missingDir,
    );
  });

  it("throws naming an empty source dir", () => {
    const emptyDir = join(tmp, "empty");
    mkdirSync(emptyDir);

    expect(() => copyExcalidrawFonts(emptyDir, join(tmp, "out"))).toThrow(
      emptyDir,
    );
  });
});

describe("resolveExcalidrawFontsDir", () => {
  it("points at the installed package fonts with Excalifont and Xiaolai files", () => {
    const fontsDir = resolveExcalidrawFontsDir();

    expect(existsSync(fontsDir)).toBe(true);
    for (const family of ["Excalifont", "Xiaolai"]) {
      const files = readdirSync(join(fontsDir, family));
      expect(files.some((file) => file.endsWith(".woff2"))).toBe(true);
    }
  });
});

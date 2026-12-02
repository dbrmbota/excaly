import { describe, expect, it } from "vitest";
import { isTokenPath, rewriteDevOrigin } from "./proxy";

describe("isTokenPath", () => {
  it("matches the token redirect path", () => {
    expect(isTokenPath("/?token=secret")).toBe(true);
    expect(isTokenPath("/?a=1&token=secret")).toBe(true);
  });

  it("does not match other paths", () => {
    expect(isTokenPath("/")).toBe(false);
    expect(isTokenPath("/src/main.tsx")).toBe(false);
    expect(isTokenPath("/?other=1")).toBe(false);
  });
});

describe("rewriteDevOrigin", () => {
  const targetOrigin = "http://127.0.0.1:3001";

  it("rewrites the same dev origin to the Go target", () => {
    expect(
      rewriteDevOrigin("http://127.0.0.1:5173", "127.0.0.1:5173", targetOrigin),
    ).toBe(targetOrigin);
  });

  it("leaves a foreign origin untouched", () => {
    expect(
      rewriteDevOrigin("http://evil.example", "127.0.0.1:5173", targetOrigin),
    ).toBe("http://evil.example");
  });

  it("leaves a missing origin omitted", () => {
    expect(
      rewriteDevOrigin(undefined, "127.0.0.1:5173", targetOrigin),
    ).toBeUndefined();
  });
});

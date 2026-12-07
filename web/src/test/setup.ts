import "@testing-library/jest-dom/vitest";
import { cleanup } from "@testing-library/react";
import { afterEach } from "vitest";

// Excalidraw reads 2d canvas support at module load; jsdom returns null without the canvas package.
HTMLCanvasElement.prototype.getContext = (() => ({})) as never;

afterEach(() => {
  cleanup();
});

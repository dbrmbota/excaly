import type { ExcalidrawProps } from "@excalidraw/excalidraw/types";
import { render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "@/App";

const observed = vi.hoisted(() => ({
  assetPathAtRender: undefined as unknown,
}));

vi.mock("@excalidraw/excalidraw", async () => {
  const React = await import("react");
  return {
    Excalidraw: (props: ExcalidrawProps) => {
      observed.assetPathAtRender = window.EXCALIDRAW_ASSET_PATH;
      React.useEffect(() => {
        props.excalidrawAPI?.({} as never);
      }, [props.excalidrawAPI]);
      return React.createElement(
        "div",
        { "data-testid": "excalidraw-canvas" },
        props.renderTopRightUI?.(false, {} as never),
        props.children,
      );
    },
  };
});

describe("App", () => {
  beforeEach(() => {
    delete window.EXCALIDRAW_ASSET_PATH;
    observed.assetPathAtRender = undefined;
  });

  it("sets the Excalidraw asset path before the editor renders", () => {
    render(<App />);

    expect(observed.assetPathAtRender).toBe("/bundle/excalidraw/");
  });

  it("mounts the editor container and the Excalidraw canvas", () => {
    render(<App />);

    expect(screen.getByTestId("excalidraw-container")).toBeInTheDocument();
    expect(screen.getByTestId("excalidraw-canvas")).toBeInTheDocument();
  });

  it("mounts the sync status badge in the editor chrome", () => {
    render(<App />);

    expect(screen.getByTestId("sync-status-badge")).toHaveAttribute(
      "data-status",
      "connecting",
    );
  });
});

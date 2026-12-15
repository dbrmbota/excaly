import type {
  Device,
  ExcalidrawImperativeAPI,
  ExcalidrawProps,
  UIAppState,
} from "@excalidraw/excalidraw/types";
import { act, fireEvent, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "@/App";

const observed = vi.hoisted(() => ({
  assetPathAtRender: undefined as unknown,
  device: {
    viewport: { isMobile: false, isLandscape: false },
    editor: { isMobile: false, canFitSidebar: true },
    isTouchScreen: false,
  } as Device,
  setOpenSidebar: null as
    | ((next: { name: string; tab?: string } | null) => void)
    | null,
}));

vi.mock("@excalidraw/excalidraw", async () => {
  const React = await import("react");
  const DeviceContext = React.createContext<Device>(observed.device);
  const SidebarContext = React.createContext<{
    openSidebar: { name: string; tab?: string } | null;
    setOpenSidebar: (next: { name: string; tab?: string } | null) => void;
  }>({
    openSidebar: null,
    setOpenSidebar: () => {},
  });
  const SidebarHeaderContext = React.createContext<{
    onClose: () => void;
    docked?: boolean;
    onDock?: (docked: boolean) => void;
  }>({ onClose: () => {} });

  const Sidebar = Object.assign(
    ({
      name,
      docked,
      onDock,
      children,
    }: {
      name: string;
      docked?: boolean;
      onDock?: (docked: boolean) => void;
      children: ReactNode;
    }) => {
      const { openSidebar, setOpenSidebar } = React.useContext(SidebarContext);
      if (openSidebar?.name !== name) {
        return null;
      }
      return React.createElement(
        SidebarHeaderContext.Provider,
        {
          value: {
            onClose: () => setOpenSidebar(null),
            docked,
            onDock,
          },
        },
        React.createElement(
          "aside",
          {
            "data-testid": `sidebar-${name}`,
            "data-docked": String(Boolean(docked)),
          },
          children,
        ),
      );
    },
    {
      Header: ({ children }: { children?: ReactNode }) => {
        const { onClose, docked, onDock } =
          React.useContext(SidebarHeaderContext);
        const device = React.useContext(DeviceContext);
        return React.createElement(
          "div",
          { "data-testid": "sidebar-header" },
          children,
          device.editor.canFitSidebar && onDock
            ? React.createElement(
                "button",
                {
                  type: "button",
                  "data-testid": "sidebar-dock",
                  "aria-pressed": String(Boolean(docked)),
                  onClick: () => onDock(!docked),
                },
                "Dock",
              )
            : null,
          React.createElement(
            "button",
            {
              type: "button",
              "aria-label": "Close",
              onClick: onClose,
            },
            "×",
          ),
        );
      },
    },
  );

  return {
    Excalidraw: (props: ExcalidrawProps) => {
      observed.assetPathAtRender = window.EXCALIDRAW_ASSET_PATH;
      const [openSidebar, setOpenSidebar] = React.useState<{
        name: string;
        tab?: string;
      } | null>(null);
      observed.setOpenSidebar = setOpenSidebar;
      const apiRef = React.useRef<ExcalidrawImperativeAPI | null>(null);
      if (apiRef.current === null) {
        apiRef.current = {
          getAppState: () => ({ selectedElementIds: {} }),
          getSceneElements: () => [],
          toggleSidebar: ({
            name,
            tab,
            force,
          }: {
            name: string;
            tab?: string;
            force?: boolean;
          }) => {
            setOpenSidebar((prev) => {
              const nextName =
                force === undefined
                  ? prev?.name === name && prev?.tab === tab
                    ? null
                    : name
                  : force
                    ? name
                    : null;
              if (!nextName) {
                return null;
              }
              return tab ? { name: nextName, tab } : { name: nextName };
            });
            return true;
          },
        } as unknown as ExcalidrawImperativeAPI;
      }
      React.useEffect(() => {
        props.excalidrawAPI?.(apiRef.current as ExcalidrawImperativeAPI);
      }, [props.excalidrawAPI]);
      return React.createElement(
        DeviceContext.Provider,
        { value: observed.device },
        React.createElement(
          SidebarContext.Provider,
          { value: { openSidebar, setOpenSidebar } },
          React.createElement(
            "div",
            { "data-testid": "excalidraw-canvas" },
            props.renderTopRightUI?.(observed.device.editor.isMobile, {
              openSidebar,
            } as UIAppState),
            props.children,
          ),
        ),
      );
    },
    Footer: ({ children }: { children?: ReactNode }) => {
      const device = React.useContext(DeviceContext);
      if (device.editor.isMobile) {
        return null;
      }
      return React.createElement(
        "footer",
        { "data-testid": "excalidraw-footer" },
        children,
        React.createElement(
          "button",
          { type: "button", "aria-label": "Help" },
          "?",
        ),
      );
    },
    Sidebar,
    useDevice: () => React.useContext(DeviceContext),
  };
});

describe("App", () => {
  beforeEach(() => {
    delete window.EXCALIDRAW_ASSET_PATH;
    observed.assetPathAtRender = undefined;
    observed.setOpenSidebar = null;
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

  it("mounts one sync status badge in the desktop footer", () => {
    render(<App />);

    const badges = screen.getAllByTestId("sync-status-badge");
    expect(badges).toHaveLength(1);
    expect(screen.getByTestId("excalidraw-footer")).toContainElement(badges[0]);
    expect(badges[0]).toHaveAttribute("data-status", "connecting");
  });

  it("mounts Notes trigger and toggles the native sidebar cleanly", () => {
    render(<App />);

    const trigger = screen.getByTestId("notes-trigger");
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    expect(
      screen.queryByTestId("sidebar-excaly-notes"),
    ).not.toBeInTheDocument();

    fireEvent.click(trigger);
    expect(trigger).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByTestId("sidebar-excaly-notes")).toBeInTheDocument();

    act(() => {
      observed.setOpenSidebar?.({ name: "default", tab: "library" });
    });
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    expect(
      screen.queryByTestId("sidebar-excaly-notes"),
    ).not.toBeInTheDocument();
  });
});

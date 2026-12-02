import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { App } from "./App";

describe("App", () => {
  it("renders the excaly heading and the placeholder message", () => {
    render(<App />);

    expect(screen.getByRole("heading", { name: "excaly" })).toBeInTheDocument();
    expect(screen.getByText("Web editor coming soon.")).toBeInTheDocument();
  });
});

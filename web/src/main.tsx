import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "@/App";
import { configureExcalidrawAssetPath } from "@/excalidrawAssets";
import "@/index.css";

configureExcalidrawAssetPath();

createRoot(document.getElementById("root") as HTMLElement).render(
  <StrictMode>
    <App />
  </StrictMode>,
);

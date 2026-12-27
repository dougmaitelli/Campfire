import i18n from "./i18n";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import "./style.css";

import { initializeTheme } from "./themes/theme";

const root = document.getElementById("root");

if (!(root instanceof HTMLElement)) {
  throw new Error(i18n.t("main.unableToStartCampfireRootElementWasNotFound"));
}

const cleanupTheme = initializeTheme((loaded) => {
  if (!loaded) {
    root.textContent = i18n.t("main.stylesUnavailable");
    return;
  }
  createRoot(root).render(
    <StrictMode>
      <App />
    </StrictMode>,
  );
});
if (import.meta.hot) import.meta.hot.dispose(cleanupTheme);

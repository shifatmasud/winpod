import { StrictMode } from "react";
import { MotionConfig } from "framer-motion";
import { createRoot } from "react-dom/client";
import { applyShadeTokens, type ShadeThemeMode } from "./theme";
import { initToken } from "./api";
import App from "./App";
import "./styles.css";

// Capture the owner token from `#t=` and scrub the hash before anything else.
initToken();

// Theme from first paint: saved mode, else system (index.html pre-paints canvas).
applyShadeTokens(
  document.documentElement,
  ((): ShadeThemeMode => {
    const q = new URLSearchParams(window.location.search).get("theme");
    if (q === "light" || q === "dark" || q === "system") return q;
    try {
      const saved = localStorage.getItem("winpod.themeMode");
      return saved === "light" || saved === "dark" ? saved : "system";
    } catch {
      return "system";
    }
  })(),
);

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <MotionConfig reducedMotion="user">
      <App />
    </MotionConfig>
  </StrictMode>,
);

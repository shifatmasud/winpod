import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// Owner UI is embedded in the WinPod Go binary and served loopback-only.
// Relative base keeps assets working at / or any sub-path the Go side picks.
export default defineConfig({
  base: "./",
  plugins: [react()],
  server: { host: "127.0.0.1", port: 5174 },
  preview: { host: "127.0.0.1", port: 4174 },
  build: {
    outDir: "dist",
    chunkSizeWarningLimit: 900,
    rollupOptions: {
      output: { manualChunks: { react: ["react", "react-dom"], motion: ["framer-motion"] } },
    },
  },
});

import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

// The Go server listens on 9191. In dev, Vite serves the UI on 5173 and
// proxies API and health calls to it.
const backend = process.env.RISKWATCH_DEV_BACKEND ?? "http://127.0.0.1:9191";

export default defineConfig({
  plugins: [react(), tailwindcss()],
  server: {
    proxy: {
      "/api": backend,
      "/healthz": backend,
    },
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
  },
});

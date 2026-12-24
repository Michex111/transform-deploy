/// <reference types="vitest/config" />
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";
import { docsMarkdown } from "./docs-markdown";

// In development the dashboard talks to a control plane running elsewhere; the browser still
// sees one origin, so cookies and CSRF behave exactly as in production.
const target = process.env.CP_DEV_TARGET ?? "http://127.0.0.1:8080";

export default defineConfig({
  plugins: [react(), tailwindcss(), docsMarkdown()],
  resolve: { alias: { "@": new URL("./src", import.meta.url).pathname } },
  server: {
    port: 5173,
    // The api role's paths, WebSockets included (the shell of a service or a sandbox), so the dashboard in development
    // works against a real control plane as it does when the api role serves the build (CP_WEB_DIR).
    proxy: {
      "/api": { target, changeOrigin: false, ws: true },
      "/auth": { target, changeOrigin: false },
      "/blob": { target, changeOrigin: false },
      "/protection": { target, changeOrigin: false },
    },
  },
  build: { outDir: "dist", sourcemap: false },
  test: {
    environment: "jsdom",
    globals: true,
    setupFiles: ["tests/support/setup.ts"],
    include: ["tests/**/*.test.{ts,tsx}"],
    css: false,
  },
});

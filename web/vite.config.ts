/// <reference types="vitest/config" />
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import { fileURLToPath } from "node:url";

// `pnpm dev` proxies the API to a local `pgairlock serve --insecure-cookies` (PGAIRLOCK_API overrides),
// so the browser sees one origin, as in production where `serve` embeds the build.
const api = process.env.PGAIRLOCK_API ?? "http://127.0.0.1:8080";
const apiPaths = ["/sessions", "/me", "/projects", "/changes", "/tokens", "/openapi.json"];

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) },
  },
  server: {
    proxy: Object.fromEntries(apiPaths.map((p) => [p, { target: api, changeOrigin: false }])),
  },
  test: {
    environment: "jsdom",
    globals: true,
    setupFiles: ["./src/test/setup.ts"],
    css: false,
  },
});

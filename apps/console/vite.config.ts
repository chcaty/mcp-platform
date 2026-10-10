import { fileURLToPath, URL } from "node:url";
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

export default defineConfig({
  root: fileURLToPath(new URL(".", import.meta.url)),
  plugins: [react(), tailwindcss()],
  build: { outDir: "dist", emptyOutDir: true },
  server: {
    port: 5173,
    watch: {
      usePolling: true,
      interval: 250,
    },
    proxy: {
      "/api": {
        // The Go Manager serves the control plane and the management API on the
        // same port; 8080 is its default.
        target: process.env.VITE_PLATFORM_URL ?? "http://localhost:8080",
        headers: process.env.MANAGER_CONSOLE_TOKEN
          ? { "x-mcp-console-token": process.env.MANAGER_CONSOLE_TOKEN }
          : undefined,
      },
      "/mcp": process.env.VITE_GATEWAY_URL ?? "http://localhost:8090",
    },
  },
});

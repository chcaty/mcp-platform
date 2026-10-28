import { defineConfig } from "vitest/config";

// Separate processes avoid intermittent worker-thread startup timeouts on WSL's
// mounted Windows filesystem. Bound parallel imports for DOM-heavy suites.
export default defineConfig({ test: { include: ["tests/**/*.test.ts"], pool: "forks", maxWorkers: 2, isolate: true } });

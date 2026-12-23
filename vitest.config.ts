import { availableParallelism } from "node:os";
import { fileURLToPath } from "node:url";
import { defineConfig } from "vitest/config";

export default defineConfig({
  test: {
    name: "frontend",
    environment: "jsdom",
    include: ["src/client/ui/test/**/*.test.ts"],
    maxWorkers: Math.min(4, availableParallelism()),
    hookTimeout: 60_000,
    testTimeout: 60_000,
    allowOnly: !process.env["CI"],
    retry: 0,
    // Keep project names visible when Vitest detects an agent's environment.
    reporters: ["default"],
    setupFiles: [fileURLToPath(new URL("./scripts/test-environment.ts", import.meta.url))],
    fakeTimers: {
      toFake: [
        "setTimeout", "clearTimeout", "setInterval", "clearInterval",
        "setImmediate", "clearImmediate", "Date", "performance",
        "requestAnimationFrame", "cancelAnimationFrame",
        "requestIdleCallback", "cancelIdleCallback",
      ],
    },
  },
});

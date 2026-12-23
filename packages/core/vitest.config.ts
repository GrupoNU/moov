import { defineConfig } from "vitest/config";

/**
 * `environment: "node"`, never jsdom: a module that needs a DOM must fail here.
 */
export default defineConfig({
  test: {
    environment: "node",
    include: ["src/**/*.test.ts"],
    restoreMocks: true,
    // The same cap as web/vite.config.ts, for the same reason (memory).
    pool: "forks",
    poolOptions: {
      forks: { maxForks: 2 },
    },
  },
});

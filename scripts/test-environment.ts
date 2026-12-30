import { mkdtempSync, realpathSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterAll, vi } from "vitest";

// Test files start without the invoking agent's credentials or socket settings.
const privateEnvironment = /^(?:ANTHROPIC|CLAUDE|CODEX|OPENAI|GEMINI|GOOGLE|CURSOR|T3CODE|LGTM)_/;
for (const name of Object.keys(process.env)) {
  if (privateEnvironment.test(name)) delete process.env[name];
}

const stateDirectory = realpathSync(mkdtempSync(join(tmpdir(), "lgtm-test-")));
process.env["LGTM_HOME"] = stateDirectory;
// Preact arms a timer beside every animation frame. The timer calls cancelAnimationFrame, so it must
// run before the test page is taken down. useRealTimers covers a file that ends on fake timers.
afterAll(async () => {
  vi.useRealTimers();
  if (typeof window !== "undefined") await new Promise((done) => setTimeout(done, 150));
});
afterAll(() => rmSync(stateDirectory, { recursive: true, force: true }));

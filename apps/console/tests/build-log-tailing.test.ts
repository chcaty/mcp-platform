import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { nextLogOffset, readLogPages, type LogSlice } from "../src/features/repositories/log-tailing";

const source = (relative: string) => readFileSync(new URL(relative, import.meta.url), "utf8");
const lines = (count: number, prefix = "line"): string[] => Array.from({ length: count }, (_, index) => `${prefix} ${index}`);
const slice = (count: number, total: number, prefix = "line"): LogSlice => ({ lines: lines(count, prefix), total });

/**
 * The build log popup used to read the log once, when it opened: a build watched
 * from the start showed “暂无日志输出。” for its whole run even though the server
 * was writing output the entire time. It now tails the log, which makes the
 * cursor arithmetic below load-bearing.
 */
describe("log tailing cursor", () => {
  it.each([300, 400])("drains a completed 1000-line log with a %i-line page cap", async (cap) => {
    const whole = lines(1000);
    const collected: string[] = [];
    const requested: number[] = [];
    let finalOffset = 0;
    await readLogPages(0, async (offset) => {
      requested.push(offset);
      return { lines: whole.slice(offset, offset + cap), total: whole.length };
    }, (page, cursor) => {
      collected.push(...page.lines);
      finalOffset = cursor.offset;
    });
    expect(collected).toEqual(whole);
    expect(finalOffset).toBe(1000);
    expect(requested).toEqual(cap === 300 ? [0, 300, 600, 900] : [0, 400, 800]);
  });

  it("starts again at zero when a replaced log is shorter than the old cursor", async () => {
    const whole = lines(40, "replacement");
    let collected = lines(500, "old");
    const requested: number[] = [];
    await readLogPages(500, async (offset) => {
      requested.push(offset);
      return { lines: whole.slice(offset, offset + 20), total: whole.length };
    }, (page, cursor) => {
      collected = cursor.replaced ? page.lines : [...collected, ...page.lines];
    });
    expect(requested).toEqual([500, 0, 20]);
    expect(collected).toEqual(whole);
  });

  it("does not apply or request more pages after cancellation", async () => {
    let cancelled = false;
    let applied = false;
    const requested: number[] = [];
    await readLogPages(0, async (offset) => {
      requested.push(offset);
      cancelled = true;
      return slice(300, 900);
    }, () => { applied = true; }, () => cancelled);
    expect(requested).toEqual([0]);
    expect(applied).toBe(false);
  });

  it("does not spin on a non-progressing malformed page", async () => {
    let requests = 0;
    await readLogPages(0, async () => { requests += 1; return { lines: [], total: 10 }; }, () => undefined);
    expect(requests).toBe(1);
  });

  it("advances by the lines that came back, not by the file's total", () => {
    // A capped reply (300 of 900 lines) must move the cursor 300 lines: jumping
    // to `total` dropped lines 300-899 and the pane stayed 600 lines short.
    expect(nextLogOffset(0, slice(300, 900))).toEqual({ offset: 300, replaced: false });
    expect(nextLogOffset(300, slice(300, 900))).toEqual({ offset: 600, replaced: false });
    // A short reply (the file has stopped growing) reports the same total again.
    expect(nextLogOffset(600, slice(50, 650))).toEqual({ offset: 650, replaced: false });
    // An empty reply leaves the cursor alone instead of skipping ahead.
    expect(nextLogOffset(650, { lines: [], total: 650 })).toEqual({ offset: 650, replaced: false });
  });

  it("reads a long log end to end without a hole in the middle", () => {
    // Walk what the server would answer for a 700-line log, 300 lines a reply.
    const whole = lines(700);
    const collected: string[] = [];
    let offset = 0;
    for (let round = 0; round < 4; round += 1) {
      const reply = { lines: whole.slice(offset, offset + 300), total: whole.length };
      const cursor = nextLogOffset(offset, reply);
      collected.push(...reply.lines);
      offset = cursor.offset;
      expect(cursor.replaced).toBe(false);
    }
    expect(collected).toEqual(whole);
    expect(offset).toBe(700);
  });

  it("restarts when the log was replaced under the same id", () => {
    // The file shrank below the cursor: a new run owns this id now, so the pane
    // takes the new reply as its whole content and re-reads from the start.
    expect(nextLogOffset(500, { lines: [], total: 0 })).toEqual({ offset: 0, replaced: true });
    expect(nextLogOffset(500, slice(20, 20, "new"))).toEqual({ offset: 20, replaced: true });
  });
});

/** The two panes must keep tailing through this helper, not their own copies. */
describe("log tailing wiring", () => {
  it("tails both panes through the shared cursor helper", () => {
    for (const panel of ["../src/features/repositories/builds-panel.tsx", "../src/features/repositories/task-dialog.tsx"]) {
      const code = source(panel);
      expect(code).toContain("readLogPages(offsetRef.current,");
      expect(code).not.toContain("Math.max(offsetRef.current, body.total");
    }
  });

  it("keeps the in-page viewer polling while the record is running", () => {
    const panel = source("../src/features/repositories/builds-panel.tsx");
    // One incremental read per tick, driven by the record's phase, and a final
    // read once it settles — never a single read at open time.
    expect(panel).toContain("readLog: (jobId: string, offset: number)");
    expect(panel).toContain("const LOG_POLL_MS = 1_200");
    expect(panel).toContain("timer = setTimeout(() => void tick(), LOG_POLL_MS)");
    expect(panel).toContain("!TERMINAL_BUILD_PHASES.has(liveJob.phase)");
    expect(panel).not.toContain("const lines = await readLog(job.id)");

    const page = source("../src/features/repositories/index.tsx");
    expect(page).toContain("/log?lines=400&offset=${offset}");
    expect(page).toContain("total: value.total ?? 0");
  });
});

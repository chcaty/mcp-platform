import { describe, expect, it } from "vitest";
import { appendLogWindow, logQuery, LOG_BYTE_BUDGET, LOG_PAGE_BUDGET, nextLogOffset, readLogPages, type ByteLogCursor, type LogSlice } from "../../../src/features/repositories/log-tailing";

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

describe("bounded cursor logs", () => {
  it("requests byte cursors while retaining old offset compatibility", () => {
    const query = new URLSearchParams(logQuery(42, { generation: "file:1", byteOffset: 100, lineOffset: 42 }, 400));
    expect(Object.fromEntries(query)).toEqual({ lines: "400", offset: "42", generation: "file:1", byteOffset: "100", lineOffset: "42" });
    expect(new URLSearchParams(logQuery(0)).get("byteOffset")).toBe("0");
  });

  it("yields after the page budget and resumes from the returned cursor", async () => {
    let count = 0;
    let saved: ByteLogCursor | undefined;
    const read = async (_offset: number, cursor?: ByteLogCursor): Promise<LogSlice> => {
      count += 1;
      return { lines: ["entry"], hasMore: count < 9, cursor: { generation: "g1", byteOffset: (cursor?.byteOffset ?? 0) + 10, lineOffset: count } };
    };
    const first = await readLogPages(0, read, (_slice, next) => { saved = next.cursor; });
    expect(count).toBe(LOG_PAGE_BUDGET);
    expect(first.complete).toBe(false);
    const second = await readLogPages(first.offset, read, () => undefined, () => false, { cursor: saved });
    expect(second.cursor?.byteOffset).toBe(80);
    expect(second.complete).toBe(false);
  });

  it("stops at the byte budget even when a response contains oversized lines", async () => {
    let count = 0;
    const result = await readLogPages(0, async () => { count += 1; return { lines: ["x".repeat(LOG_BYTE_BUDGET)], total: 10 }; }, () => undefined);
    expect(count).toBe(1);
    expect(result.complete).toBe(false);
  });

  it("tracks byte progress when a very long line has no completed line yet", async () => {
    let collected: string[] = [];
    let count = 0;
    const result = await readLogPages(0, async () => {
      count += 1;
      return { lines: [count === 1 ? "first" : "second"], continued: count > 1, partial: count === 1, hasMore: count === 1, cursor: { generation: "g1", byteOffset: count * 10, lineOffset: count === 1 ? 0 : 1 } };
    }, (page) => { collected = appendLogWindow(collected, page.lines, page.continued); });
    expect(result.complete).toBe(true);
    expect(collected).toEqual(["firstsecond"]);
  });

  it("normalizes CRLF that crosses pages without deleting a literal previous CR", () => {
    const previous = appendLogWindow([], ["foo\r"]);
    // The file ended in CR, then a later append starts in LF.
    expect(appendLogWindow(previous, ["", "bar"], true, true)).toEqual(["foo", "bar"]);
    // A later append starts in CRLF, so the earlier CR was literal data.
    expect(appendLogWindow(previous, ["", "bar"], true, false)).toEqual(["foo\r", "bar"]);
  });

  it("clears the previous window on explicit rotation even if the new log is longer", async () => {
    let collected = ["old"];
    await readLogPages(1, async () => ({ lines: ["new"], reset: true, hasMore: false, cursor: { generation: "g2", byteOffset: 999, lineOffset: 10 } }), (page, cursor) => {
      collected = appendLogWindow(cursor.replaced ? [] : collected, page.lines, page.continued);
    }, () => false, { cursor: { generation: "g1", byteOffset: 100, lineOffset: 1 } });
    expect(collected).toEqual(["new"]);
  });

  it("caps the window by UTF-8 bytes and lines without breaking Unicode", () => {
    const result = appendLogWindow(lines(2_000), ["😀".repeat(LOG_BYTE_BUDGET)]);
    expect(result).toHaveLength(1);
    expect(new TextEncoder().encode(result.join("\n")).length).toBeLessThanOrEqual(LOG_BYTE_BUDGET);
    expect(result[0]).not.toContain("�");
    expect(appendLogWindow(lines(2_000), ["last"])).toHaveLength(2_000);
  });
});

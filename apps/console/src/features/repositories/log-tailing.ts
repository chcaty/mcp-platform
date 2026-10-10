/** Bounded log reads and display windows shared by all repository log viewers. */
export const LOG_PAGE_BUDGET = 4;
export const LOG_BYTE_BUDGET = 256 * 1024;
export const LOG_WINDOW_LINES = 2_000;
export const LOG_WINDOW_NOTICE = "仅显示最近 2000 行 / 256 KiB 日志";

export interface ByteLogCursor {
  generation: string;
  byteOffset: number;
  lineOffset: number;
}

export interface LogSlice {
  lines: string[];
  /** Present on the legacy line-offset endpoint only. */
  total?: number;
  cursor?: ByteLogCursor;
  hasMore?: boolean;
  reset?: boolean;
  continued?: boolean;
  partial?: boolean;
  trimPreviousCR?: boolean;
}

export interface LogCursor {
  offset: number;
  replaced: boolean;
  cursor?: ByteLogCursor;
}

export function logQuery(offset: number, cursor?: ByteLogCursor, lines = 300): string {
  const query = new URLSearchParams({ lines: String(lines), offset: String(offset), byteOffset: String(cursor?.byteOffset ?? 0), lineOffset: String(cursor?.lineOffset ?? offset) });
  if (cursor) query.set("generation", cursor.generation);
  return query.toString();
}

export function nextLogOffset(offset: number, slice: LogSlice): LogCursor {
  if (slice.cursor) return { offset: slice.cursor.lineOffset, replaced: Boolean(slice.reset), cursor: slice.cursor };
  if ((slice.total ?? 0) < offset) return { offset: slice.lines.length, replaced: true };
  return { offset: offset + slice.lines.length, replaced: Boolean(slice.reset) };
}

/** Keep both text and array work bounded, even when a single line is enormous. */
export function appendLogWindow(previous: string[], incoming: string[], continued = false, trimPreviousCR = false): string[] {
  const added = [...incoming];
  let retained = previous;
  if (trimPreviousCR && retained[retained.length - 1]?.endsWith("\r")) {
    retained = [...retained.slice(0, -1), retained[retained.length - 1]!.slice(0, -1)];
  }
  if (continued && retained.length && added.length) {
    added[0] = retained[retained.length - 1]! + added[0];
    retained = retained.slice(0, -1);
  }
  const candidates = [...retained.slice(-LOG_WINDOW_LINES), ...added.slice(-LOG_WINDOW_LINES)].slice(-LOG_WINDOW_LINES);
  const encoder = new TextEncoder();
  let remaining = LOG_BYTE_BUDGET;
  const result: string[] = [];
  for (let index = candidates.length - 1; index >= 0 && remaining > 0; index -= 1) {
    const line = candidates[index]!;
    const bytes = encoder.encode(line);
    const separator = result.length ? 1 : 0;
    if (bytes.length + separator <= remaining) {
      result.push(line);
      remaining -= bytes.length + separator;
    } else {
      // Skip leading continuation bytes so a clipped Unicode character is not
      // replaced with U+FFFD (which could exceed the remaining byte budget).
      let start = bytes.length - Math.max(0, remaining - separator);
      while (start < bytes.length && (bytes[start]! & 0xc0) === 0x80) start += 1;
      if (start < bytes.length) result.push(new TextDecoder().decode(bytes.subarray(start)));
      break;
    }
  }
  return result.reverse();
}

/** One polling turn has a fixed page/byte budget; callers resume if incomplete. */
export async function readLogPages(
  offset: number,
  read: (offset: number, cursor?: ByteLogCursor) => Promise<LogSlice>,
  append: (slice: LogSlice, cursor: LogCursor) => void,
  cancelled: () => boolean = () => false,
  options: { cursor?: ByteLogCursor; maxPages?: number; maxBytes?: number } = {},
): Promise<{ complete: boolean; offset: number; cursor?: ByteLogCursor }> {
  let cursor = options.cursor;
  let bytes = 0;
  const encoder = new TextEncoder();
  for (let page = 0; page < (options.maxPages ?? LOG_PAGE_BUDGET) && bytes < (options.maxBytes ?? LOG_BYTE_BUDGET) && !cancelled(); page += 1) {
    const slice = await read(offset, cursor);
    if (cancelled()) return { complete: false, offset, cursor };
    const next = nextLogOffset(offset, slice);
    append(slice, next);
    bytes += slice.lines.reduce((size, line) => size + encoder.encode(line).length + 1, 0);
    const advanced = next.cursor
      ? next.cursor.generation !== cursor?.generation || next.cursor.byteOffset > (cursor?.byteOffset ?? -1)
      : next.replaced || next.offset > offset;
    offset = next.offset;
    cursor = next.cursor;
    const hasMore = slice.hasMore ?? offset < (slice.total ?? offset);
    if (!hasMore || !advanced) return { complete: true, offset, cursor };
  }
  return { complete: false, offset, cursor };
}

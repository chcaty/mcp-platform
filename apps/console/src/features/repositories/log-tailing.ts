/**
 * Cursor arithmetic for the incremental log tailing used by the build log popup
 * and the live task popup.
 *
 * The server answers `/log?offset=N&lines=300` with the lines *after* `N` — capped
 * at `lines` — plus `total`, the file's whole line count. Two rules follow:
 *
 *  - The cursor must advance by the number of lines that actually came back.
 *    Advancing it to `total` skipped every line the capped reply had to leave
 *    out, so a long build's log arrived with a hole in the middle.
 *  - A `total` below the cursor means the file was replaced (a new run under the
 *    same id), and the pane has to restart from the beginning of the new log.
 */
export interface LogSlice {
  lines: string[];
  total: number;
}

export interface LogCursor {
  /** Offset to request next. */
  offset: number;
  /** True when the reply belongs to a replaced log and `lines` replaces the pane. */
  replaced: boolean;
}

export function nextLogOffset(offset: number, slice: LogSlice): LogCursor {
  if (slice.total < offset) return { offset: slice.lines.length, replaced: true };
  return { offset: offset + slice.lines.length, replaced: false };
}

/** Drain the available pages before a terminal task stops polling. */
export async function readLogPages(
  offset: number,
  read: (offset: number) => Promise<LogSlice>,
  append: (slice: LogSlice, cursor: LogCursor) => void,
  cancelled: () => boolean = () => false,
): Promise<void> {
  while (!cancelled()) {
    const slice = await read(offset);
    if (cancelled()) return;
    const cursor = nextLogOffset(offset, slice);
    append(slice, cursor);
    if (cursor.offset >= slice.total || (!cursor.replaced && cursor.offset <= offset)) return;
    offset = cursor.offset;
  }
}

/** Browser preferences are optional when storage is blocked or unavailable. */
export function readPreference(key: string): string | undefined {
  try { return window.localStorage.getItem(key) ?? undefined; }
  catch { return undefined; }
}

export function writePreference(key: string, value?: string): void {
  try {
    if (value === undefined) window.localStorage.removeItem(key);
    else window.localStorage.setItem(key, value);
  } catch { /* The current tab still keeps the preference in memory. */ }
}

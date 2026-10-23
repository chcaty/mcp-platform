/** Keep React state stable when a poll returns the same JSON document. */
export function retainUnchangedValue<T>(previous: T, incoming: T): T {
  return JSON.stringify(previous) === JSON.stringify(incoming) ? previous : incoming;
}

/** Preserve unchanged entries even when another service joins or changes. */
export function retainUnchangedEntries<T extends { id: string }>(previous: T[], incoming: T[]): T[] {
  const byId = new Map(previous.map((entry) => [entry.id, entry]));
  const next = incoming.map((entry) => {
    const existing = byId.get(entry.id);
    return existing ? retainUnchangedValue(existing, entry) : entry;
  });
  return next.length === previous.length && next.every((entry, index) => entry === previous[index]) ? previous : next;
}

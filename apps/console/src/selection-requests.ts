/** A response belongs to the selection and request that started it. */
export function createSelectionRequests() {
  let selection: string | undefined;
  let generation = 0;
  let latestRequest = 0;

  return {
    select(key: string) {
      if (selection === key) return;
      selection = key;
      generation += 1;
    },
    begin(): () => boolean {
      const selectedGeneration = generation;
      const request = ++latestRequest;
      return () => generation === selectedGeneration && latestRequest === request;
    },
    invalidate() { generation += 1; },
  };
}

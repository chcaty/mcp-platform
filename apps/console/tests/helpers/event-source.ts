import { vi } from "vitest";

export class TestEventSource extends EventTarget {
  static CONNECTING = 0; static OPEN = 1; static CLOSED = 2;
  static instances: TestEventSource[] = [];
  readyState = TestEventSource.CONNECTING;
  onerror: ((event: Event) => void) | null = null;
  close = vi.fn(() => { this.readyState = TestEventSource.CLOSED; });
  constructor(readonly url: string) { super(); TestEventSource.instances.push(this); }
  send(kind: string, payload: unknown) {
    if (kind === "ready") this.readyState = TestEventSource.OPEN;
    this.dispatchEvent(new MessageEvent(kind, { data: JSON.stringify(payload) }));
  }
  fail(permanent = false) {
    this.readyState = permanent ? TestEventSource.CLOSED : TestEventSource.CONNECTING;
    this.onerror?.(new Event("error"));
  }
  static current() { return TestEventSource.instances.filter((source) => source.readyState !== TestEventSource.CLOSED).at(-1)!; }
}

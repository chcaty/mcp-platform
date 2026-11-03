import type { AppBridge } from "@modelcontextprotocol/ext-apps/app-bridge";

type Bridge = Pick<AppBridge, "teardownResource" | "close">;
const closing = new WeakMap<Bridge, Promise<void>>();

/** All stop paths, including App-initiated shutdown, use the SDK handshake. */
export function teardownApp(bridge: Bridge): Promise<void> {
  const previous = closing.get(bridge);
  if (previous) return previous;
  const operation = closeBridge(bridge);
  closing.set(bridge, operation);
  return operation;
}

async function closeBridge(bridge: Bridge): Promise<void> {
  try {
    await bridge.teardownResource({}, { timeout: 1_000 });
  } catch { /* An unresponsive App cannot prevent the host from closing it. */ }
  finally {
    await bridge.close().catch(() => undefined);
  }
}

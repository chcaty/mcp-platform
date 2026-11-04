// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useCopyFeedback } from "../../src/lib/use-copy-feedback";

const { copyText } = vi.hoisted(() => ({ copyText: vi.fn() }));
vi.mock("../../src/lib/clipboard", () => ({ copyText }));

let root: Root | undefined;
let host: HTMLDivElement;
let feedback: ReturnType<typeof useCopyFeedback>;

function Probe({ scope, text = "log" }: { scope: string; text?: string }) {
  feedback = useCopyFeedback(scope);
  return React.createElement("button", { onClick: () => void feedback.copy(text) }, feedback.state);
}

async function render(scope: string, text?: string) {
  await act(async () => root!.render(React.createElement(Probe, { scope, text })));
}

function deferred() {
  let resolve!: (value: boolean) => void;
  const promise = new Promise<boolean>((done) => { resolve = done; });
  return { promise, resolve };
}

beforeEach(() => {
  vi.useFakeTimers();
  copyText.mockReset().mockResolvedValue(true);
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root?.unmount());
  host.remove();
  vi.useRealTimers();
});

it("keeps the newest copy feedback when an older attempt fails afterward", async () => {
  const first = deferred();
  copyText.mockReturnValueOnce(first.promise);
  await render("service");
  let older!: Promise<boolean | undefined>;
  await act(async () => { older = feedback.copy("old log"); });
  await act(async () => { expect(await feedback.copy("new log")).toBe(true); });
  await act(async () => first.resolve(false));
  expect(await older).toBeUndefined();
  expect(host.textContent).toBe("copied");
});

it("discards a copy after leaving its scope, including a return to the same item", async () => {
  const first = deferred();
  copyText.mockReturnValueOnce(first.promise);
  await render("A");
  let older!: Promise<boolean | undefined>;
  await act(async () => { older = feedback.copy("A log"); });
  await render("B");
  await render("A");
  await act(async () => first.resolve(true));
  expect(await older).toBeUndefined();
  expect(host.textContent).toBe("idle");
  await act(async () => { await feedback.copy("current log"); });
  await render("B");
  expect(host.textContent).toBe("idle");
  expect(vi.getTimerCount()).toBe(0);
});

it("gives a repeated copy its own feedback lifetime and reports current failures", async () => {
  await render("service");
  await act(async () => { await feedback.copy("first"); });
  await act(async () => { await vi.advanceTimersByTimeAsync(1_000); });
  await act(async () => { await feedback.copy("second"); });
  await act(async () => { await vi.advanceTimersByTimeAsync(1_000); });
  expect(host.textContent).toBe("copied");
  await act(async () => { await vi.advanceTimersByTimeAsync(600); });
  expect(host.textContent).toBe("idle");
  copyText.mockResolvedValueOnce(false);
  await act(async () => { expect(await feedback.copy("failed")).toBe(false); });
  expect(host.textContent).toBe("failed");
});

it.each(["pending", "copied"])("cleans up a %s copy when its owner unmounts", async (phase) => {
  const pending = deferred();
  if (phase === "pending") copyText.mockReturnValueOnce(pending.promise);
  await render("service");
  let operation!: Promise<boolean | undefined>;
  await act(async () => { operation = feedback.copy("log"); });
  await act(async () => { root!.unmount(); root = undefined; });
  await act(async () => pending.resolve(true));
  expect(await operation).toBe(phase === "pending" ? undefined : true);
  expect(vi.getTimerCount()).toBe(0);
});

it("keeps copied feedback when new log lines arrive within the same scope", async () => {
  await render("service", "first line");
  await act(async () => host.querySelector("button")!.click());
  await render("service", "first line\nnew line");
  expect(host.textContent).toBe("copied");
  await act(async () => host.querySelector("button")!.click());
  expect(copyText).toHaveBeenLastCalledWith("first line\nnew line");
});

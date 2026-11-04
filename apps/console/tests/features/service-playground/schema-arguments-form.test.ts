// @vitest-environment jsdom
import React, { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { Tool } from "../../../src/model";
import { SchemaArgumentsForm } from "../../../src/features/service-playground/schema-arguments-form";

const tool: Tool = { name: "upload", inputSchema: { type: "object", properties: {
  file: { type: "string" }, filename: { type: "string" }, note: { type: "string" },
} } };
const adapters = { file: { encoding: "base64" as const, filenameArgument: "filename" } };
const changed = vi.fn();
let host: HTMLDivElement;
let root: Root | undefined;
let setDraft!: React.Dispatch<React.SetStateAction<Record<string, unknown>>>;

function Editor({ selected }: { selected: Tool }) {
  const [value, setValue] = useState<Record<string, unknown>>({ note: "original" });
  setDraft = setValue;
  return React.createElement(SchemaArgumentsForm, { tool: selected, fileInputs: adapters, value,
    onChange: (next) => { changed(next); setValue(next); },
  });
}
async function render(selected = tool) {
  await act(async () => root!.render(React.createElement(Editor, { selected })));
}
function pendingFile() {
  let finish!: (value: ArrayBuffer) => void;
  const file = new File(["pending"], "report.txt", { type: "text/plain" });
  Object.defineProperty(file, "arrayBuffer", { value: () => new Promise<ArrayBuffer>((resolve) => { finish = resolve; }) });
  return { file, finish: () => finish(new Uint8Array([1, 2, 3]).buffer) };
}
async function choose(file: File) {
  const input = host.querySelector<HTMLInputElement>('input[type="file"]')!;
  Object.defineProperty(input, "files", { configurable: true, value: [file] });
  await act(async () => input.dispatchEvent(new Event("change", { bubbles: true })));
}

beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  changed.mockReset();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root?.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

it.each(["tool", "schema", "removed"])("ignores a completed file read after its %s changes", async (change) => {
  const pending = pendingFile();
  await render();
  await choose(pending.file);
  const selected = change === "tool" ? { ...tool, name: "another-upload" }
    : change === "schema" ? { ...tool, inputSchema: { ...tool.inputSchema, required: ["file"] } }
    : { ...tool, inputSchema: { type: "object", properties: { note: { type: "string" } } } };
  await render(selected);
  await act(async () => pending.finish());
  expect(changed).not.toHaveBeenCalled();
  expect(host.textContent).not.toContain("report.txt");
});

it.each(["clear", "unmount"])("invalidates a pending file read on %s", async (action) => {
  const pending = pendingFile();
  await render();
  await choose(pending.file);
  if (action === "clear") {
    await act(async () => [...host.querySelectorAll("button")].find((button) => button.textContent === "清除")!.click());
    expect(changed).toHaveBeenCalledExactlyOnceWith({ note: "original" });
  } else {
    await act(async () => { root!.unmount(); root = undefined; });
  }
  changed.mockClear();
  await act(async () => pending.finish());
  expect(changed).not.toHaveBeenCalled();
});

it("ignores a read when the field is externally cleared", async () => {
  await render();
  await act(async () => setDraft({ file: "previous", filename: "previous.txt" }));
  const pending = pendingFile();
  await choose(pending.file);
  await act(async () => setDraft({}));
  expect(host.querySelector<HTMLInputElement>('input[type="file"]')!.disabled).toBe(false);
  await act(async () => pending.finish());
  expect(changed).not.toHaveBeenCalled();
});

it("preserves edits made during encoding, permits the same filename again and clears the paired filename", async () => {
  const pending = pendingFile();
  await render();
  await choose(pending.file);
  await act(async () => setDraft({ note: "edited while encoding" }));
  await act(async () => pending.finish());
  expect(changed).toHaveBeenLastCalledWith({ file: "AQID", filename: "report.txt", note: "edited while encoding" });
  expect(host.textContent).toContain("report.txt");
  const replacement = new File(["new"], "report.txt");
  Object.defineProperty(replacement, "arrayBuffer", { value: async () => new Uint8Array([4]).buffer });
  await choose(replacement);
  expect(changed).toHaveBeenLastCalledWith({ file: "BA==", filename: "report.txt", note: "edited while encoding" });
  expect(host.querySelector<HTMLInputElement>('input[type="file"]')!.value).toBe("");
  await act(async () => [...host.querySelectorAll("button")].find((button) => button.textContent === "清除")!.click());
  expect(changed).toHaveBeenLastCalledWith({ note: "edited while encoding" });
});

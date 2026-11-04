// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { copyText } from "../../src/lib/clipboard";

let clipboardDescriptor: PropertyDescriptor | undefined;
let commandDescriptor: PropertyDescriptor | undefined;
beforeEach(() => {
  clipboardDescriptor = Object.getOwnPropertyDescriptor(navigator, "clipboard");
  commandDescriptor = Object.getOwnPropertyDescriptor(document, "execCommand");
});
afterEach(() => {
  if (clipboardDescriptor) Object.defineProperty(navigator, "clipboard", clipboardDescriptor);
  else Reflect.deleteProperty(navigator, "clipboard");
  if (commandDescriptor) Object.defineProperty(document, "execCommand", commandDescriptor);
  else Reflect.deleteProperty(document, "execCommand");
  document.body.replaceChildren();
});

function clipboard(value: unknown) { Object.defineProperty(navigator, "clipboard", { configurable: true, value }); }
function command(value: unknown) { Object.defineProperty(document, "execCommand", { configurable: true, value }); }
function focusInput() {
  const input = document.createElement("input");
  document.body.append(input);
  input.focus();
  return input;
}

it("uses the modern clipboard without changing focus or adding a textarea", async () => {
  const writeText = vi.fn(async () => undefined);
  clipboard({ writeText });
  const input = focusInput();
  expect(await copyText("sample text")).toBe(true);
  expect(writeText).toHaveBeenCalledExactlyOnceWith("sample text");
  expect(document.activeElement).toBe(input);
  expect(document.querySelector("textarea")).toBeNull();
});

it.each(["unavailable", "denied"])("copies on HTTP when the modern API is %s", async (mode) => {
  clipboard(mode === "denied" ? { writeText: vi.fn(async () => { throw new Error("denied"); }) } : undefined);
  const input = focusInput();
  const exec = vi.fn(() => {
    const area = document.querySelector("textarea")!;
    expect(area.value).toBe("sample text");
    area.focus();
    return true;
  });
  command(exec);
  expect(await copyText("sample text")).toBe(true);
  expect(exec).toHaveBeenCalledExactlyOnceWith("copy");
  expect(document.querySelector("textarea")).toBeNull();
  expect(document.activeElement).toBe(input);
});

it.each([false, "throw"])("cleans up and restores focus after a failed legacy copy (%s)", async (result) => {
  clipboard(undefined);
  const input = focusInput();
  command(() => {
    document.querySelector("textarea")!.focus();
    if (result === "throw") throw new Error("unavailable");
    return result;
  });
  expect(await copyText("sample text")).toBe(false);
  expect(document.querySelector("textarea")).toBeNull();
  expect(document.activeElement).toBe(input);
});

// @vitest-environment jsdom
import React, { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { Button } from "../../src/components/button";

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

it("keeps ordinary form actions from submitting and respects disabled actions", async () => {
  const submit = vi.fn((event: React.FormEvent) => event.preventDefault());
  const action = vi.fn();
  await act(async () => root.render(React.createElement("form", { onSubmit: submit },
    React.createElement(Button, { onClick: action }, "检查"),
    React.createElement(Button, { disabled: true, onClick: action }, "保存"),
  )));
  await act(async () => {
    for (const button of host.querySelectorAll("button")) button.click();
  });
  expect(action).toHaveBeenCalledTimes(1);
  expect(submit).not.toHaveBeenCalled();
});

it("supports the explicit submit action in a dialog footer outside the form", async () => {
  const submit = vi.fn((event: React.FormEvent) => event.preventDefault());
  await act(async () => root.render(React.createElement(React.Fragment, null,
    React.createElement("form", { id: "authorization-form", onSubmit: submit }),
    React.createElement(Button, { type: "submit", form: "authorization-form", variant: "primary" }, "生成授权码"),
  )));
  await act(async () => host.querySelector("button")!.click());
  expect(submit).toHaveBeenCalledTimes(1);
});

it("keeps persistent toggle state separate from pointer interaction", async () => {
  function Toggle() {
    const [pressed, setPressed] = useState(false);
    return React.createElement(Button, { variant: "ghost", size: "xs", iconOnly: true, "aria-label": "显示 Token", "aria-pressed": pressed, onClick: () => setPressed(!pressed) }, "显示");
  }
  await act(async () => root.render(React.createElement(Toggle)));
  const button = host.querySelector("button")!;
  await act(async () => button.click());
  expect(button.getAttribute("aria-pressed")).toBe("true");
  await act(async () => button.click());
  expect(button.getAttribute("aria-pressed")).toBe("false");
});

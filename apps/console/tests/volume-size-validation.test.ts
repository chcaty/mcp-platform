import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { invalidVolumeSizes, parseVolumeSizes } from "../src/features/repositories/index";

const source = (relative: string) => readFileSync(new URL(relative, import.meta.url), "utf8");

/** The single source line carrying `needle`, for one-line wiring assertions. */
const line = (text: string, needle: string): string => {
  const found = text.split("\n").filter((entry) => entry.includes(needle));
  expect(found.length, `expected exactly one line containing "${needle}"`).toBeGreaterThan(0);
  return found.join("\n");
};

describe("publish form volume sizes", () => {
  it("keeps a valid Kubernetes quantity and drops blank fields", () => {
    expect(parseVolumeSizes({ data: "5Gi", cache: "   ", logs: "500Mi" }))
      .toEqual({ sizes: { data: "5Gi", logs: "500Mi" }, invalid: [] });
    expect(parseVolumeSizes({ data: "  " })).toEqual({ sizes: undefined, invalid: [] });
    // A unit-less quantity is legal (Kubernetes reads it as bytes).
    expect(parseVolumeSizes({ data: "1024" }).sizes).toEqual({ data: "1024" });
  });

  it("reports a mistyped size instead of dropping it silently", () => {
    const parsed = parseVolumeSizes({ data: "10 GB" });
    expect(parsed.invalid).toEqual(["data"]);
    // The invalid value must not reach the deploy request as a size override.
    expect(parsed.sizes).toBeUndefined();
    expect(invalidVolumeSizes({ data: "10 GB", cache: "2Gi" })).toEqual(["data"]);
    expect(invalidVolumeSizes({ data: "5Gi" })).toEqual([]);
  });

  // The form renders through a Headless UI portal, which react-dom/server does
  // not render, so its wiring is pinned on the source — the same way the
  // log-dialog tests pin the modal chrome.
  it("shows the invalid value in the form and blocks both deploy buttons", () => {
    const dialog = source("../src/features/repositories/mcp-publish-dialog.tsx");
    expect(dialog).toContain("invalidVolumeSizeNames");
    expect(dialog).toContain("容量格式不合法");
    for (const label of ["部署已有镜像", "构建并部署"]) {
      const button = line(dialog, label);
      expect(button).toContain("disabled={busy");
      expect(button).toContain("!volumeSizesValid");
    }
  });

  it("refuses to submit a deploy whose size is invalid", () => {
    const view = source("../src/features/repositories/index.tsx");
    // Both deploy paths run the same guard before they hand the screen to the
    // task dialog: "部署已有镜像" and "构建并部署".
    expect(view.match(/const invalidSizes = volumeSizeError\(parsedVolumeSizes\.invalid\);/g)).toHaveLength(2);
    expect(view.match(/if \(invalidSizes\) \{ setError\(invalidSizes\); return; \}/g)).toHaveLength(2);
  });
});

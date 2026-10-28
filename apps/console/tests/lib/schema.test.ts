import { describe, expect, it } from "vitest";
import { bytesToBase64, fileToDataUri, isOpenAiFileParameter } from "../../src/lib/schema";

describe("console schema file fields", () => {
  it("recognizes OpenAI host-managed file parameters without changing their value", () => {
    const tool = { name: "import", _meta: { "openai/fileParams": ["file"] } };
    expect(isOpenAiFileParameter(tool, "file")).toBe(true);
    expect(isOpenAiFileParameter(tool, "other")).toBe(false);
  });

  it("encodes bytes without a data URL prefix", () => {
    expect(bytesToBase64(new Uint8Array([0, 1, 2, 253, 254, 255]))).toBe("AAEC/f7/");
  });

  it("creates the configured data URI representation", async () => {
    const file = new File([new Uint8Array([1, 2, 3])], "a b.pdf", { type: "application/pdf" });
    expect(await fileToDataUri(file)).toBe("data:application/pdf;name=a%20b.pdf;base64,AQID");
  });
});

import { expect, it } from "vitest";
import { skillFileKind, skillFileMediaType, skillFileText } from "../../../src/features/skills/skill-file-format";

it("reads BOM-marked UTF-16 attachments without changing binary downloads", () => {
  expect(skillFileText({ path: "note.txt", mediaType: "application/octet-stream", encoding: "base64", content: btoa(String.fromCharCode(0xff, 0xfe, 0x2d, 0x4e)) })).toBe("中");
  expect(skillFileText({ path: "binary.bin", mediaType: "application/octet-stream", encoding: "base64", content: "AAE=" })).toBeUndefined();
});

it("classifies SVG, PDF and media before treating their payload as plain text", () => {
  expect(skillFileKind("icon.svg", "text/xml")).toBe("image");
  expect(skillFileKind("notes.pdf", "text/plain")).toBe("pdf");
  expect(skillFileKind("clip.mp4", "application/octet-stream")).toBe("video");
  expect(skillFileKind("voice.mp3", "application/octet-stream")).toBe("audio");
  expect(skillFileMediaType("worker.mjs", "text/plain")).toBe("text/javascript");
});

import type { SkillFileContent } from "../../model";

const mediaTypes: Record<string, string> = {
  svg: "image/svg+xml", png: "image/png", jpg: "image/jpeg", jpeg: "image/jpeg", gif: "image/gif", webp: "image/webp", avif: "image/avif", bmp: "image/bmp", ico: "image/x-icon",
  pdf: "application/pdf", mp3: "audio/mpeg", wav: "audio/wav", ogg: "audio/ogg", flac: "audio/flac", m4a: "audio/mp4", mp4: "video/mp4", webm: "video/webm", mov: "video/quicktime",
  html: "text/html", htm: "text/html", css: "text/css", js: "text/javascript", mjs: "text/javascript", json: "application/json", txt: "text/plain",
};

export function skillFileMediaType(path: string, supplied = "application/octet-stream"): string {
  return mediaTypes[path.split(".").pop()?.toLowerCase() ?? ""] ?? supplied.split(";", 1)[0]!.toLowerCase();
}

export function skillFileBlob(file: SkillFileContent): Blob {
  const bytes = file.encoding === "base64" ? Uint8Array.from(atob(file.content), (character) => character.charCodeAt(0)) : file.content;
  return new Blob([bytes], { type: skillFileMediaType(file.path, file.mediaType) });
}

export function skillFileText(file: SkillFileContent | undefined): string | undefined {
  if (!file) return;
  if (file.encoding === "utf8") return file.content;
  try {
    const bytes = Uint8Array.from(atob(file.content), (character) => character.charCodeAt(0));
    if (bytes[0] === 0xff && bytes[1] === 0xfe) return new TextDecoder("utf-16le", { fatal: true }).decode(bytes.subarray(2));
    if (bytes[0] === 0xfe && bytes[1] === 0xff) return new TextDecoder("utf-16be", { fatal: true }).decode(bytes.subarray(2));
  } catch { /* Keep undecodable bytes available for download. */ }
}

export function skillFileKind(path: string, supplied?: string): "image" | "pdf" | "audio" | "video" | "text" {
  const type = skillFileMediaType(path, supplied);
  if (type.startsWith("image/")) return "image";
  if (type.startsWith("audio/")) return "audio";
  if (type.startsWith("video/")) return "video";
  return type === "application/pdf" ? "pdf" : "text";
}

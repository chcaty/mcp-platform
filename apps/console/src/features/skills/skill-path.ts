export function localSkillPath(base: string, target: string): string | undefined {
  if (/^[a-z][a-z0-9+.-]*:/i.test(target) || target.startsWith("/") || target.startsWith("\\")) return;
  let decoded: string;
  try { decoded = decodeURIComponent(target.split(/[?#]/, 1)[0]!); } catch { return; }
  if (!decoded || decoded.includes("\\") || decoded.includes("\0")) return;
  const parts = base.split("/").slice(0, -1);
  for (const part of decoded.split("/")) {
    if (part === "..") { if (!parts.length) return; parts.pop(); }
    else if (part && part !== ".") parts.push(part);
  }
  return parts.join("/");
}

export const SKILL_ASSET_ORIGIN = "https://skill-preview.invalid";
export function skillAssetUrl(path: string): string {
  return `${SKILL_ASSET_ORIGIN}/${path.split("/").map(encodeURIComponent).join("/")}`;
}

export function skillAssetPath(base: string, target: string): string | undefined {
  if (target.startsWith(SKILL_ASSET_ORIGIN + "/")) target = target.slice(SKILL_ASSET_ORIGIN.length);
  if (target.startsWith("//")) return;
  return target.startsWith("/") ? localSkillPath("", target.slice(1)) : localSkillPath(base, target);
}

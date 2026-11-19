import { describe, expect, it } from "vitest";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { localSkillPath, SkillMarkdown } from "../../../src/features/skills/skill-markdown";
import type { SkillDetail } from "../../../src/model";

describe("Skill previews", () => {
  it("resolves references inside the Skill while rejecting escaping paths", () => {
    expect(localSkillPath("references/guide.md", "../scripts/check.py")).toBe("scripts/check.py");
    for (const href of ["../../secret", "%2e%2e/%2e%2e/secret", "/etc/passwd", "file:///etc/passwd", "javascript:alert(1)", "\\private", "%00"]) {
      expect(localSkillPath("references/guide.md", href)).toBeUndefined();
    }
  });

  it("renders instructions without executing embedded HTML or dangerous links", () => {
    const detail: SkillDetail = { skill: { id: "id", source: "repository", repoId: "repo", path: "review", name: "review", description: "review", commit: "a".repeat(40) }, body: "", files: [{ path: "references/guide.md", size: 10 }] };
    const html = renderToStaticMarkup(createElement(SkillMarkdown, { api: async () => { throw new Error("unexpected fetch"); }, scope: "test", detail,
      file: "SKILL.md", onOpenFile: () => {}, body: '# Review\n\n<script>alert(1)</script>\n\n[unsafe](javascript:alert)\n\n[guide](references/guide.md)\n\n![external](https://example.com/tracker.png)' }));
    expect(html).toMatch(/<h1 id="skill-[^"]+-review">Review<\/h1>/);
    expect(html).not.toContain("<script");
    expect(html).not.toContain("javascript:");
    expect(html).toContain('src="https://example.com');
    expect(html).toContain('referrerPolicy="no-referrer"');
    expect(html).toContain("guide</button>");
  });
});

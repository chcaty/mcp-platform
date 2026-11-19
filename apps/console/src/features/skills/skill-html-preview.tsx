import { useEffect, useMemo, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import type { ApiClient } from "../../api";
import type { SkillDetail } from "../../model";
import { HtmlPreview } from "../../components/html-preview";
import { ContentLoading } from "../../components/content-loading";
import { InlineNotice } from "../../components/inline-notice";
import { Button } from "../../components/button";
import { skillFileQuery } from "./queries";
import { prepareSkillHtml } from "./skill-html-assets";
import { skillAssetPath } from "./skill-path";
import { skillFileBlob } from "./skill-file-format";

export function SkillHtmlPreview({ api, scope, detail, file, body, onOpenFile }: {
  api: ApiClient; scope: string; detail: SkillDetail; file: string; body: string; onOpenFile: (path: string, fragment?: string) => void;
}) {
  const client = useQueryClient();
  const [attempt, setAttempt] = useState(0);
  const files = useMemo(() => new Set(detail.files.map((item) => item.path)), [detail.files]);
  const key = useMemo(() => ({}), [detail.skill.id, detail.skill.commit, file, body, attempt]);
  const read = useMemo(() => async (path: string) => {
    if (!files.has(path)) throw new Error(`Skill 中找不到引用文件：${path}`);
    if ((detail.files.find((item) => item.path === path)?.size ?? 0) > 1048576) throw new Error(`引用文件超过 1 MiB 在线读取上限：${path}`);
    return client.fetchQuery(skillFileQuery(api, scope, detail.skill.id, detail.skill.commit, path));
  }, [api, client, scope, detail.skill.id, detail.skill.commit, detail.files, files]);
  const [result, setResult] = useState<{ key: object; html?: string; error?: string }>();
  useEffect(() => {
    let active = true;
    void prepareSkillHtml(body, file, files, read).then((html) => { if (active) setResult({ key, html }); })
      .catch((error: unknown) => { if (active) setResult({ key, error: error instanceof Error ? error.message : String(error) }); });
    return () => { active = false; };
  }, [body, file, files, read, key]);
  const current = result?.key === key ? result : undefined;
  if (!current) return <ContentLoading label="正在准备 HTML 与引用附件…" />;
  if (current.error) return <InlineNotice tone="danger">{current.error}<Button size="sm" className="ml-2" onClick={() => setAttempt((value) => value + 1)}>重试</Button></InlineNotice>;
  return <HtmlPreview interactive html={current.html!} title={file} fileBase={file}
    readFile={async (reference) => { const path = skillAssetPath(file, reference); if (!path) throw new Error("引用路径不在 Skill 内"); return skillFileBlob(await read(path)); }}
    onOpenFile={(reference) => { const path = skillAssetPath(file, reference); if (!path || !files.has(path)) throw new Error("引用文件不在 Skill 目录中"); onOpenFile(path, new URL(reference).hash.slice(1) || undefined); }} />;
}

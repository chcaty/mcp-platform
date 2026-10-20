import type { RepositoryView } from "../../model";

export type RepositorySyncNotice = { tone: "success" | "warning"; text: string };

export function repositorySyncNotice(previous: RepositoryView | undefined, next: RepositoryView): RepositorySyncNotice {
  if (next.checkout?.error) return { tone: "warning", text: `检查失败：${next.checkout.error}` };
  if (!next.checkout?.commit) return { tone: "warning", text: "未能确认远端源码版本。" };

  const commit = next.checkout.commit.slice(0, 12);
  if (previous?.checkout?.commit === next.checkout.commit) return { tone: "success", text: `已是最新版本 ${commit}。` };
  if (!previous?.checkout?.commit) return { tone: "success", text: `已是最新版本 ${commit}。` };

  const previousMcps = new Map((previous.checkout.mcps ?? []).map((mcp) => [mcp.id, mcp]));
  const nextIds = new Set(next.checkout.mcps.map((mcp) => mcp.id));
  const changed = next.checkout.mcps.filter((mcp) => {
    const prior = previousMcps.get(mcp.id);
    return !prior || Boolean(prior.sourceRevision && mcp.sourceRevision && prior.sourceRevision !== mcp.sourceRevision);
  });
  const removed = [...previousMcps.keys()].filter((id) => !nextIds.has(id));
  if (changed.length || removed.length) {
    const parts = [changed.length && `${changed.length} 个 MCP 源码有变化`, removed.length && `${removed.length} 个 MCP 已移除`].filter(Boolean).join("，");
    return { tone: "warning", text: `${parts}（${commit}）。` };
  }
  const unknown = next.checkout.mcps.some((mcp) => {
    const prior = previousMcps.get(mcp.id);
    return Boolean(prior && (!prior.sourceRevision || !mcp.sourceRevision));
  });
  if (unknown) return { tone: "warning", text: `仓库已更新至 ${commit}；旧记录没有 MCP 源码指纹，请按需确认一次构建。` };
  return { tone: "success", text: `仓库有新提交 ${commit}，当前 MCP 的构建内容没有变化。` };
}

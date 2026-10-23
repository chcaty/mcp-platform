import type { User } from "../../model";

export type PlaygroundIdentity =
  | { status: "loading" }
  | { status: "ready"; user: User }
  | { status: "error"; message: string };

/** The Gateway returns structuredContent; older MCP peers may only return text content. */
export function resolvedPlaygroundUser(result: unknown): User {
  if (!result || typeof result !== "object") throw new Error("网关未返回用户身份");
  const toolResult = result as { structuredContent?: unknown; content?: { type?: string; text?: string }[]; isError?: boolean };
  if (toolResult.isError) throw new Error(toolResult.content?.find((item) => item.type === "text")?.text ?? "用户身份查询失败");
  let value = toolResult.structuredContent;
  if (value === undefined) {
    const text = toolResult.content?.find((item) => item.type === "text")?.text;
    if (text) {
      try { value = JSON.parse(text) as unknown; } catch { throw new Error("网关返回的用户身份格式无效"); }
    }
  }
  if (!value || typeof value !== "object" || typeof (value as User).subject !== "string" || !(value as User).subject.trim()) {
    throw new Error("网关未返回有效的用户身份");
  }
  return value as User;
}

export function playgroundIdentityLabel(identity: PlaygroundIdentity, hasToken: boolean): string {
  if (identity.status === "loading") return "识别中…";
  if (identity.status === "error") return hasToken ? "验证失败" : "身份不可用";
  const name = identity.user.username?.trim() || identity.user.subject;
  return name === "anonymous" ? "匿名用户" : name;
}

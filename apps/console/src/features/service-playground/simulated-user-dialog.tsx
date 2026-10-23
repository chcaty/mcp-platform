import { useEffect, useState } from "react";
import { KeyRound, Play, UserRoundSearch } from "lucide-react";
import { FormDialog } from "../../components/form-dialog";

export function SimulatedUserDialog({ open, draft, identityError, onDraftChange, onClose, onClear, onSave, onTestCurrentUser }: {
  open: boolean;
  draft: string;
  identityError?: string;
  onDraftChange: (value: string) => void;
  onClose: () => void;
  onClear: () => void;
  onSave: () => void;
  onTestCurrentUser: (token: string) => Promise<unknown>;
}) {
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<unknown>();
  const [testError, setTestError] = useState<string>();
  useEffect(() => {
    if (!open) return;
    setTestResult(undefined);
    setTestError(undefined);
  }, [open, draft]);
  const testCurrentUser = async () => {
    setTesting(true);
    setTestResult(undefined);
    setTestError(undefined);
    try {
      const result = await onTestCurrentUser(draft.trim());
      const structured = result && typeof result === "object" && "structuredContent" in result
        ? (result as { structuredContent?: unknown }).structuredContent : result;
      setTestResult(structured);
    } catch (reason) {
      setTestError(reason instanceof Error ? reason.message : String(reason));
    } finally {
      setTesting(false);
    }
  };

  const hasToken = Boolean(draft.trim());

  return <FormDialog
    open={open}
    onClose={onClose}
    icon={KeyRound}
    title={<span className="flex flex-wrap items-center gap-2">Playground 模拟用户<span className={hasToken ? "rounded-full bg-accent-soft px-2 py-0.5 text-[11px] font-medium text-accent" : "rounded-full bg-surface-muted px-2 py-0.5 text-[11px] font-medium text-muted"}>{hasToken ? "JWT 模拟" : "匿名用户"}</span></span>}
    description="仅用于模拟 MCP 最终调用者。它与当前登录的平台账号相互独立，不改变 Console 管理权限和 MCP 分配范围。"
    closeLabel="关闭模拟用户设置"
    panelClassName="max-w-[600px]"
    footer={<>
      {hasToken ? <button className="secondary-button mr-auto max-sm:order-last max-sm:mr-0 max-sm:w-full" onClick={onClear}>改为匿名调用</button> : <span className="mr-auto text-xs text-muted max-sm:hidden">当前不会向 MCP 调用附加身份 JWT</span>}
      <button className="secondary-button" onClick={onClose}>取消</button>
      <button className="primary-button" onClick={onSave}>保存模拟用户</button>
    </>}
  >
        <label className="block text-[13px] font-medium">
          <span className="flex items-center justify-between gap-3"><span>模拟用户 JWT</span><span className="text-xs font-normal text-muted">留空即模拟匿名用户</span></span>
          <textarea className="mt-2 min-h-28 w-full resize-y rounded-control border border-border bg-surface-subtle p-3 font-mono text-xs leading-5 outline-none focus:border-border-strong focus:ring-2 focus:ring-accent/30" value={draft} onChange={(event) => onDraftChange(event.target.value)} placeholder="粘贴 JWT，例如 eyJhbGciOi…" spellCheck={false} />
        </label>

        <section className="mt-3 overflow-hidden rounded-card border border-border-subtle bg-surface-subtle">
          <div className="flex items-center gap-3 p-3 max-sm:flex-wrap">
            <span className="grid size-8 flex-none place-items-center rounded-ui bg-surface-muted text-copy"><UserRoundSearch size={16} /></span>
            <div className="min-w-0 flex-1"><strong className="block text-[13px] font-medium">验证模拟用户</strong><span className="block text-xs leading-5 text-muted">调用 <code className="font-mono">platform_get_current_user</code> 查看网关实际解析并透传给 MCP 的用户。</span></div>
            <button className="secondary-button flex-none max-sm:w-full" onClick={() => void testCurrentUser()} disabled={testing}><Play size={14} />{testing ? "验证中…" : "验证模拟用户"}</button>
          </div>
          {(testError || identityError) && <p className="mx-3 mb-3 break-words rounded-ui bg-danger-soft px-3 py-2 text-xs leading-5 text-danger">身份查询失败：{testError || identityError}</p>}
          {testResult !== undefined && <div className="border-t border-border-subtle p-3"><div className="mb-2 text-xs font-medium text-copy">解析结果</div><pre className="m-0 max-h-44 overflow-auto whitespace-pre-wrap break-words rounded-ui bg-surface-muted p-3 font-mono text-xs leading-5 text-copy">{JSON.stringify(testResult, null, 2)}</pre></div>}
        </section>
  </FormDialog>;
}

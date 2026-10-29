import { useEffect, useRef, useState } from "react";
import { CheckCircle2, Eye, EyeOff, UserRound } from "lucide-react";
import { FormDialog } from "../../components/form-dialog";
import { playgroundIdentityLabel, resolvedPlaygroundUser } from "./identity";

export function SimulatedUserDialog({ open, draft, currentIdentityLabel, identityError, onDraftChange, onClose, onClear, onSave, onTestCurrentUser }: {
  open: boolean;
  draft: string;
  currentIdentityLabel: string;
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
  const [verifiedLabel, setVerifiedLabel] = useState<string>();
  const [visible, setVisible] = useState(false);
  const request = useRef(0);
  useEffect(() => {
    request.current++;
    setTesting(false);
    setTestResult(undefined);
    setTestError(undefined);
    setVerifiedLabel(undefined);
    return () => { request.current++; };
  }, [open, draft]);
  useEffect(() => { if (!open) setVisible(false); }, [open]);
  const testCurrentUser = async () => {
    const version = ++request.current;
    setTesting(true);
    setTestResult(undefined);
    setTestError(undefined);
    setVerifiedLabel(undefined);
    try {
      const result = await onTestCurrentUser(draft.trim());
      if (version !== request.current) return;
      const user = resolvedPlaygroundUser(result);
      setVerifiedLabel(playgroundIdentityLabel({ status: "ready", user }, Boolean(draft.trim())));
      setTestResult(user);
    } catch (reason) {
      if (version === request.current) setTestError(reason instanceof Error ? reason.message : String(reason));
    } finally {
      if (version === request.current) setTesting(false);
    }
  };
  const hasToken = Boolean(draft.trim());

  return <FormDialog
    open={open}
    onClose={onClose}
    icon={UserRound}
    title="模拟用户"
    description="设置工具、资源和提示词调用时使用的业务身份，不影响模型部署与发布授权。"
    closeLabel="关闭模拟用户设置"
    panelClassName="max-w-[520px]"
    footer={<>
      {hasToken && <button className="secondary-button mr-auto" onClick={onClear}>恢复默认身份</button>}
      <button className="secondary-button" onClick={onClose}>取消</button>
      <button className="primary-button" onClick={onSave}>应用身份</button>
    </>}
  >
    <div className="mb-5 flex min-w-0 items-baseline gap-3 text-sm"><span className="flex-none text-xs text-muted">当前身份</span><strong className="min-w-0 break-all font-medium text-ink">{currentIdentityLabel}</strong></div>
    <label htmlFor="simulated-user-token" className="text-[13px] font-medium text-ink">身份 Token（JWT）</label>
    <div className="mt-2 flex items-center rounded-control border border-border bg-surface-subtle pr-1 focus-within:border-accent/50 focus-within:ring-2 focus-within:ring-accent/20">
      <input id="simulated-user-token" aria-describedby="simulated-user-token-hint" type={visible ? "text" : "password"} className="h-10 min-w-0 flex-1 border-0 bg-transparent px-3 font-mono text-xs outline-none" value={draft} onChange={(event) => onDraftChange(event.target.value)} placeholder="粘贴用户 JWT" autoComplete="off" spellCheck={false} />
      <button type="button" className="icon-button compact flex-none" aria-label={visible ? "隐藏 Token" : "显示 Token"} aria-pressed={visible} onClick={() => setVisible(!visible)}>{visible ? <EyeOff aria-hidden="true" size={15} /> : <Eye aria-hidden="true" size={15} />}</button>
    </div>
    <p id="simulated-user-token-hint" className="mt-2 text-xs leading-5 text-muted">留空时不附加 JWT，实际身份由网关决定。填写后可先验证，再应用到后续调用。</p>
    <div className="mt-4 flex flex-wrap items-center gap-3">
      <button className="secondary-button compact" onClick={() => void testCurrentUser()} disabled={testing}>{testing ? "验证中…" : "验证身份"}</button>
      {verifiedLabel && <span role="status" className="flex min-w-0 items-center gap-1.5 text-xs text-copy"><CheckCircle2 aria-hidden="true" size={14} className="flex-none text-success" /><span className="break-all">已验证：{verifiedLabel}</span></span>}
    </div>
    {(testError || identityError) && <p role="alert" className="mt-3 break-words rounded-ui bg-danger-soft px-3 py-2 text-xs leading-5 text-danger">身份查询失败：{testError || identityError}</p>}
    {testResult !== undefined && <details className="mt-4 border-t border-border-subtle pt-3"><summary className="cursor-pointer text-xs text-copy">查看网关返回详情</summary><pre tabIndex={0} aria-label="身份验证结果" className="mt-2 max-h-44 overflow-auto whitespace-pre-wrap break-all rounded-ui bg-surface-subtle p-3 font-mono text-xs leading-5 text-copy focus-visible:outline-2 focus-visible:outline-accent">{JSON.stringify(testResult, null, 2)}</pre></details>}
  </FormDialog>;
}

import { useCallback, useEffect, useRef, useState } from "react";
import { ApiError, type ApiClient } from "../../api";
import { copyText } from "../../components/common";
import type { RepositorySshKeyResult, SshPublicKeyResult } from "../../model";

export const REPOSITORY_ID_PATTERN = /^[a-zA-Z0-9][a-zA-Z0-9_-]*$/;

type RepositoryKeyState = {
  id: string;
  key?: RepositorySshKeyResult;
  busy: boolean;
  error?: string;
  notice?: string;
  copied: boolean;
};

/** Keeps a deploy key attached to the repository id it belongs to. */
export function useRepositoryKeys(api: ApiClient, repoId: string, sshEnabled: boolean, registered: boolean, editorOpen: boolean) {
  const currentId = useRef(repoId);
  currentId.current = repoId;
  const ticket = useRef(0);
  const [state, setState] = useState<RepositoryKeyState>();
  const visible = state?.id === repoId ? state : undefined;
  const [platformKey, setPlatformKey] = useState<SshPublicKeyResult>();
  const [platformKeyBusy, setPlatformKeyBusy] = useState(false);
  const [platformKeyError, setPlatformKeyError] = useState<string>();
  const [platformCopied, setPlatformCopied] = useState(false);

  const clearRepoKey = useCallback(() => {
    ticket.current++;
    setState(undefined);
  }, []);

  useEffect(() => {
    if (!sshEnabled || !registered) return;
    const request = ++ticket.current;
    setState({ id: repoId, busy: true, copied: false });
    void api<RepositorySshKeyResult>(`/api/repositories/${encodeURIComponent(repoId)}/ssh-key`)
      .then((key) => {
        if (ticket.current === request && currentId.current === repoId) {
          setState({ id: repoId, key, busy: false, copied: false });
        }
      }).catch((reason) => {
        if (ticket.current !== request || currentId.current !== repoId) return;
        // A missing dedicated key is normal; other failures need to be visible.
        const error = reason instanceof ApiError && reason.status === 404 ? undefined
          : reason instanceof Error ? reason.message : String(reason);
        setState({ id: repoId, busy: false, error, copied: false });
      });
    return () => { ticket.current++; };
  }, [api, registered, repoId, sshEnabled]);

  useEffect(() => {
    if (!editorOpen || !sshEnabled || visible?.key) return;
    let active = true;
    setPlatformKeyBusy(true);
    setPlatformKeyError(undefined);
    setPlatformCopied(false);
    void api<SshPublicKeyResult>("/api/settings/ssh-public-key", { method: "GET" })
      .then((key) => { if (active) setPlatformKey(key); })
      .catch((reason) => {
        if (!active) return;
        setPlatformKey(undefined);
        setPlatformKeyError(reason instanceof Error ? reason.message : String(reason));
      }).finally(() => { if (active) setPlatformKeyBusy(false); });
    return () => { active = false; };
  }, [api, editorOpen, sshEnabled, visible?.key]);

  const generateRepoKey = async (regenerate: boolean) => {
    if (!REPOSITORY_ID_PATTERN.test(repoId)) {
      setState({ id: repoId, busy: false, error: "请先填写合法的仓库 ID（字母/数字开头，可含 - 和 _）。", copied: false });
      return;
    }
    const request = ++ticket.current;
    setState({ id: repoId, key: visible?.key, busy: true, copied: false });
    try {
      const key = await api<RepositorySshKeyResult>(`/api/repositories/${encodeURIComponent(repoId)}/ssh-key`, {
        method: "POST", body: JSON.stringify({ regenerate }),
      });
      if (ticket.current !== request || currentId.current !== repoId) return;
      setState({
        id: repoId, key, busy: false, copied: false,
        notice: regenerate ? "已生成新的密钥对：Git 服务上该仓库的旧公钥已失效，请粘贴下面的新公钥。"
          : key.created === false ? "该仓库已有专属密钥，已直接复用；如需更换请点“重新生成”。" : undefined,
      });
    } catch (reason) {
      if (ticket.current === request && currentId.current === repoId) {
        setState({ id: repoId, key: visible?.key, busy: false, copied: false,
          error: reason instanceof Error ? reason.message : String(reason) });
      }
    }
  };

  const copyRepoKey = async () => {
    if (!visible?.key?.publicKey) return;
    if (await copyText(visible.key.publicKey)) {
      setState((current) => current?.id === repoId ? { ...current, copied: true } : current);
      setTimeout(() => setState((current) => current?.id === repoId ? { ...current, copied: false } : current), 1500);
    } else {
      setState((current) => current?.id === repoId ? { ...current, error: "浏览器不允许自动复制，请手动选中公钥文本复制。" } : current);
    }
  };

  const copyPlatformKey = async () => {
    if (!platformKey?.publicKey) return;
    if (await copyText(platformKey.publicKey)) {
      setPlatformCopied(true);
      setTimeout(() => setPlatformCopied(false), 1500);
    } else {
      setPlatformKeyError("浏览器不允许自动复制，请手动选中公钥文本复制。");
    }
  };

  return {
    repoKey: visible?.key, repoKeyBusy: visible?.busy ?? false, repoKeyError: visible?.error,
    repoKeyNotice: visible?.notice, repoKeyCopied: visible?.copied ?? false,
    platformKey, platformKeyBusy, platformKeyError, platformCopied,
    clearRepoKey, generateRepoKey, copyRepoKey, copyPlatformKey,
  };
}

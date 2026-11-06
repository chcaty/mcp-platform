import { useEffect, useRef, useState } from "react";
import { ApiError, apiErrorMessage, type ApiClient } from "../../api";
import { createSelectionRequests } from "../../lib/selection-requests";
import { useCopyFeedback } from "../../lib/use-copy-feedback";
import type { RepositorySshKeyResult, SshPublicKeyResult } from "../../model";

export const REPOSITORY_ID_PATTERN = /^[a-zA-Z0-9][a-zA-Z0-9_-]*$/;
const copyError = "浏览器不允许自动复制，请手动选中公钥文本复制。";

type RepositoryKeyState = {
  current: () => boolean;
  key?: RepositorySshKeyResult;
  writing?: boolean;
  error?: string;
  notice?: string;
};

/** Mounted for a single editor session. A key result belongs to its repository and authentication mode. */
export function useRepositoryKeys(api: ApiClient, repoId: string, sshEnabled: boolean, registered: boolean) {
  const scope = JSON.stringify([repoId, sshEnabled, registered]);
  const requests = useRef(createSelectionRequests());
  requests.current.select(scope);
  const activeWrite = useRef<() => boolean>(undefined);
  const [state, setState] = useState<RepositoryKeyState>();
  const visible = state?.current() ? state : undefined;
  const repoKeyLoading = sshEnabled && registered && !visible;
  const repoKeyWriting = visible?.writing === true;
  const path = `/api/repositories/${encodeURIComponent(repoId)}/ssh-key`;

  useEffect(() => {
    const selection = requests.current;
    const controller = new AbortController();
    if (sshEnabled && registered) {
      const current = selection.begin();
      setState(undefined);
      void api<RepositorySshKeyResult>(path, { signal: controller.signal })
        .then((key) => { if (current()) setState({ current, key }); })
        .catch((reason) => {
          if (!current()) return;
          const missing = reason instanceof ApiError && reason.status === 404;
          setState({ current, error: missing ? undefined : apiErrorMessage(reason) });
        });
    }
    return () => { selection.invalidate(); controller.abort(); };
  }, [api, path, registered, sshEnabled]);

  // An existing repository uses its fallback only after the dedicated key is confirmed missing.
  const validId = REPOSITORY_ID_PATTERN.test(repoId);
  const showFallback = sshEnabled && validId && !repoKeyLoading && !repoKeyWriting && !visible?.key && !visible?.error;
  const [platform, setPlatform] = useState<{ key?: SshPublicKeyResult; error?: string }>();
  useEffect(() => {
    setPlatform(undefined);
    if (!showFallback) return;
    const controller = new AbortController();
    void api<SshPublicKeyResult>("/api/settings/ssh-public-key", { signal: controller.signal })
      .then((key) => { if (!controller.signal.aborted) setPlatform({ key }); })
      .catch((reason) => { if (!controller.signal.aborted) setPlatform({ error: apiErrorMessage(reason) }); });
    return () => controller.abort();
  }, [api, showFallback]);

  const generateRepoKey = async (regenerate: boolean) => {
    if (!sshEnabled || !validId || repoKeyLoading || activeWrite.current?.()) return;
    if (regenerate && (!registered || !visible?.key)) return;
    const current = requests.current.begin();
    activeWrite.current = current;
    setState({ current, key: visible?.key, writing: true });
    try {
      const key = await api<RepositorySshKeyResult>(path, { method: "POST", body: JSON.stringify({ regenerate }) });
      if (current()) setState({
        current, key, notice: regenerate ? "已生成新的密钥对，请在 Git 服务上更新该仓库的部署公钥。"
          : key.created === false ? "该仓库已有专属密钥，已直接复用。" : undefined,
      });
    } catch (reason) {
      // The server may already have rotated the key before the response failed.
      if (current()) setState({ current, error: apiErrorMessage(reason) });
    } finally {
      if (activeWrite.current === current) activeWrite.current = undefined;
    }
  };

  const repoCopy = useCopyFeedback(JSON.stringify([scope, visible?.key?.publicKey, repoKeyWriting]));
  const platformKey = showFallback ? platform?.key : undefined;
  const platformCopy = useCopyFeedback(JSON.stringify([scope, platformKey?.publicKey]));
  return {
    repoKey: visible?.key, repoKeyLoading, repoKeyWriting, repoKeyNotice: visible?.notice,
    repoKeyError: repoCopy.state === "failed" ? copyError : visible?.error, repoKeyCopied: repoCopy.state === "copied",
    platformKey, platformKeyBusy: showFallback && !platform,
    platformKeyError: platformCopy.state === "failed" ? copyError : showFallback ? platform?.error : undefined,
    platformCopied: platformCopy.state === "copied",
    generateRepoKey,
    copyRepoKey: () => { if (visible?.key && !repoKeyWriting) return repoCopy.copy(visible.key.publicKey); },
    copyPlatformKey: () => { if (platformKey) return platformCopy.copy(platformKey.publicKey); },
  };
}

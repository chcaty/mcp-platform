import { Copy, KeyRound } from "lucide-react";
import type { RepositorySshKeyResult, SshPublicKeyResult } from "../../model";

/**
 * The SSH deploy key of the repository being registered.
 *
 * Git hosts such as Gitea attach a deploy key to exactly one repository, so a
 * key belongs to the repository form rather than to a platform-wide settings
 * page: it is generated per repository, persisted server-side, and its public
 * half is copied from here into that repository's deploy keys.
 *
 * Until such a key is generated the platform pulls the repository with the
 * platform-wide key instead, so this panel also surfaces that key's public half
 * — the repository form is the only place left that can show it.
 */
export function RepositoryDeployKeyPanel({ repoId, idValid, deployKey, busy, copied, notice, error, onGenerate, onCopy, platformKey, platformKeyBusy, platformKeyError, platformCopied, onCopyPlatformKey }: {
  repoId: string;
  /** False while the id is empty or does not match the server-side pattern. */
  idValid: boolean;
  /** Named `deployKey` on purpose: React consumes a prop called `key`. */
  deployKey?: RepositorySshKeyResult;
  busy: boolean;
  copied: boolean;
  notice?: string;
  error?: string;
  onGenerate: (regenerate: boolean) => void;
  onCopy: () => void;
  /**
   * Public half of the platform-wide fallback key, shown while this repository
   * has no key of its own: that is the key the platform actually pulls it with,
   * and removing the SSH 公钥 tab left it with nowhere else to be read from.
   */
  platformKey?: SshPublicKeyResult;
  platformKeyBusy?: boolean;
  platformKeyError?: string;
  platformCopied?: boolean;
  onCopyPlatformKey?: () => void;
}) {
  return <div className="col-span-full rounded-ui border border-border-subtle bg-surface-subtle p-3 [&>pre]:m-0 [&>pre]:mt-2 [&>pre]:max-h-[200px] [&>pre]:overflow-auto [&>pre]:whitespace-pre-wrap [&>pre]:break-all [&>pre]:rounded-ui [&>pre]:bg-surface [&>pre]:p-3 [&>pre]:font-mono [&>pre]:text-xs [&>pre]:leading-5 [&>pre]:text-ink">
    <div className="flex flex-wrap items-center gap-2 text-xs text-copy [&>span]:mr-auto [&>span]:flex [&>span]:min-w-0 [&>span]:items-center [&>span]:gap-2 [&_em]:not-italic [&_em]:text-success">
      <span><KeyRound size={15} />仓库专属部署密钥{idValid ? <code className="mono truncate">{repoId}</code> : null}</span>
      {copied && <em>已复制</em>}
      {deployKey
        ? <>
            <button type="button" className="secondary-button compact" onClick={() => onCopy()}><Copy size={13} />复制公钥</button>
            <button type="button" className="secondary-button compact" onClick={() => onGenerate(true)} disabled={busy}>{busy ? "生成中…" : "重新生成"}</button>
          </>
        : <button type="button" className="primary-button compact" onClick={() => onGenerate(false)} disabled={busy || !idValid}>{busy ? "生成中…" : "生成密钥对"}</button>}
    </div>

    {deployKey
      ? <>
          <pre>{deployKey.publicKey}</pre>
          <p className="inline-note">把上面的公钥添加到 Git 服务上<strong>这一个仓库</strong>的部署公钥（Gitea/GitLab 的 Deploy Key 一把只能绑一个仓库，所以每个仓库各生成一把）。私钥由平台保管，随数据库/数据目录持久化，更新容器不会丢失。</p>
        </>
      : <>
          <p className="inline-note">{!repoId ? "填写仓库 ID 后即可生成该仓库专属的 SSH 密钥对。" : !idValid ? "仓库 ID 只能由字母/数字开头，可含 - 和 _。" : "还没有专属密钥。点“生成密钥对”，再把公钥粘贴到 Git 服务上该仓库的部署公钥。"}</p>

          {/* No key of its own yet, so the platform falls back to the
              platform-wide key: the operator needs its public half right here,
              otherwise there is nothing to paste into the Git host. */}
          <div className="mt-3 flex flex-wrap items-center gap-2 text-xs text-copy [&>span]:mr-auto [&>span]:flex [&>span]:min-w-0 [&>span]:items-center [&>span]:gap-2 [&_em]:not-italic [&_em]:text-success">
            <span><KeyRound size={15} />平台默认公钥{platformCopied ? <em>已复制</em> : null}</span>
            {platformKey && onCopyPlatformKey && <button type="button" className="secondary-button compact" onClick={() => onCopyPlatformKey()}><Copy size={13} />复制公钥</button>}
          </div>
          {platformKeyBusy && <p className="inline-note">正在读取平台默认公钥…</p>}
          {!platformKeyBusy && platformKey && <pre>{platformKey.publicKey}</pre>}
          {!platformKeyBusy && !platformKey && platformKeyError && <p className="inline-note text-danger" role="alert">未能读取平台默认公钥：{platformKeyError}</p>}
          {!platformKeyBusy && platformKey && <p className="inline-note">没生成专属密钥时，平台就用这把密钥克隆尚未单独配钥的仓库：把它加到 Git 服务上（该仓库的部署公钥或账号公钥都行）。完整回退顺序：本仓库专属密钥 → <code className="mono">MCP_GIT_SSH_SECRET</code> → 本平台默认密钥。</p>}
        </>}

    {notice && <p className="inline-note">{notice}</p>}
    {error && <p className="inline-note text-danger" role="alert">{error}</p>}
  </div>;
}

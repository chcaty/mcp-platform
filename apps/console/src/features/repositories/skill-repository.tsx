import { useState } from "react";
import { RefreshCw, Settings2 } from "lucide-react";
import { useQueryClient } from "@tanstack/react-query";
import { apiErrorMessage, useApi } from "../../api";
import { useManagementScope } from "../../app/management-queries";
import { Button } from "../../components/button";
import { InlineNotice } from "../../components/inline-notice";
import { PageBody } from "../../components/page-shell";
import { PageIntro } from "../../components/page-intro";
import type { RepositoryView } from "../../model";
import { SkillsView } from "../skills";
import { skillKeys } from "../skills/queries";

export function SkillRepositoryView({ repository, onReposChanged, onOpenSettings, onOpenSkill }: {
  repository: RepositoryView; onReposChanged: () => Promise<void>; onOpenSettings: () => void; onOpenSkill?: (id: string) => void;
}) {
  const api = useApi();
  const scope = useManagementScope();
  const queries = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [selected, setSelected] = useState<string>();
  async function sync() {
    setBusy(true);
    setError(undefined);
    try {
      await api(`/api/repositories/${encodeURIComponent(repository.spec.id)}/sync`, { method: "POST" });
      await onReposChanged();
      await queries.invalidateQueries({ queryKey: skillKeys.all(scope) });
    } catch (reason) { setError(apiErrorMessage(reason)); }
    finally { setBusy(false); }
  }
  return <PageBody>
    <PageIntro className="mb-4" title={repository.spec.displayName ?? repository.spec.id} description={`${repository.spec.url} · ${repository.spec.ref}`}
      actions={<><Button onClick={() => void sync()} disabled={busy || !repository.spec.enabled}><RefreshCw size={15} />{busy ? "同步中…" : "同步仓库"}</Button><Button onClick={onOpenSettings}><Settings2 size={15} />仓库设置</Button></>} />
    {(error || repository.checkout?.error) && <InlineNotice className="mb-4" tone="danger">{error ?? repository.checkout?.error}</InlineNotice>}
    {repository.checkout?.issues?.map((issue) => <InlineNotice key={issue.subdir + issue.message} className="mb-2" tone="warning">{issue.subdir} · {issue.message}</InlineNotice>)}
    <SkillsView key={repository.spec.id} api={api} repositoryId={repository.spec.id} selectedId={selected} repositoriesEnabled
      onSelect={(id) => { if (id && onOpenSkill) onOpenSkill(id); else setSelected(id); }} onOpenRepository={() => setSelected(undefined)} />
  </PageBody>;
}

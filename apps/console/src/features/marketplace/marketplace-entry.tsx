import { useQuery } from "@tanstack/react-query";
import { ArrowLeft } from "lucide-react";
import { ApiError, apiErrorMessage, type ApiClient } from "../../api";
import { useManagementScope } from "../../app/management-queries";
import type { PlatformMode } from "../../model";
import type { ServiceTab } from "../../app/navigation/console-location";
import { Button } from "../../components/button";
import { ContentLoading } from "../../components/content-loading";
import { InlineNotice } from "../../components/inline-notice";
import { MarketplaceDetail } from "./marketplace-detail";
import { marketEntryQuery } from "./marketplace-queries";
import { MarketReleasePanel, supportsMarketReleases } from "./release-panel";

type Props = {
  api: ApiClient;
  platformMode?: PlatformMode;
  selectedId: string;
  onSelect: (id?: string) => void;
  onOpenService: (id: string, tab?: ServiceTab) => void;
  onOpenRepository: (id: string) => void;
};

/** A missing source invalidates its cached actions; temporary failures keep its last snapshot. */
export function MarketplaceEntryView({ api, platformMode, selectedId, onSelect, onOpenService, onOpenRepository }: Props) {
  const scope = useManagementScope();
  const detail = useQuery(marketEntryQuery(api, scope, selectedId));
  const unavailable = detail.error instanceof ApiError && [401, 403, 404].includes(detail.error.status);
  const entry = unavailable ? undefined : detail.data;
  const error = detail.error ? apiErrorMessage(detail.error) : undefined;
  return <>
    {detail.isPending && <ContentLoading label="正在读取 MCP 资料…" />}
    {error && <InlineNotice tone="danger" className="mb-4">{detail.error instanceof ApiError && detail.error.status === 404 ? "该 MCP 目录条目已不存在，请返回市场选择其他条目。" : `读取 MCP 资料失败：${error}`}
      <div className="mt-2 flex gap-2"><Button size="sm" onClick={() => onSelect()}><ArrowLeft aria-hidden="true" size={14} />返回市场</Button><Button size="sm" disabled={detail.isFetching} onClick={() => void detail.refetch()}>重试</Button></div>
    </InlineNotice>}
    {entry && <MarketplaceDetail entry={entry} platformMode={platformMode} onBack={() => onSelect()} onOpenService={onOpenService} onOpenRepository={onOpenRepository}
      refreshing={detail.isFetching} onRefresh={() => void detail.refetch()}
      releases={supportsMarketReleases(entry) ? <MarketReleasePanel key={entry.id} api={api} entry={entry} platformMode={platformMode} onOpenRepository={onOpenRepository} onOpenService={onOpenService} /> : undefined} />}
  </>;
}

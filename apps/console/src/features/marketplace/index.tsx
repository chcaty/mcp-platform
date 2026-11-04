import type { ApiClient } from "../../api";
import type { PlatformMode } from "../../model";
import type { ServiceTab } from "../../app/navigation/console-location";
import type { MarketplaceFilters } from "./model";
import { MarketplaceEntryView } from "./marketplace-entry";
import { MarketplaceListView } from "./marketplace-list";

type Props = {
  api: ApiClient;
  platformMode?: PlatformMode;
  selectedId?: string;
  filters: MarketplaceFilters;
  onFiltersChange: (filters: MarketplaceFilters) => void;
  onSelect: (id?: string) => void;
  onOpenService: (id: string, tab?: ServiceTab) => void;
  onOpenRepository: (id: string) => void;
};

/** Keep list filters in the app while each view owns only its active request. */
export function MarketplaceView({ api, platformMode, selectedId, filters, onFiltersChange, onSelect, onOpenService, onOpenRepository }: Props) {
  return selectedId
    ? <MarketplaceEntryView key={selectedId} api={api} platformMode={platformMode} selectedId={selectedId} onSelect={onSelect} onOpenService={onOpenService} onOpenRepository={onOpenRepository} />
    : <MarketplaceListView api={api} filters={filters} onFiltersChange={onFiltersChange} onSelect={onSelect} onOpenService={onOpenService} />;
}

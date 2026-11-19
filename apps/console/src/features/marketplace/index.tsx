import { Tab } from "@headlessui/react";
import { PageTabBar, PageTabGroup, PageTabPanel, PageTabPanels, primaryTabClass } from "../../components/page-tabs";
import { useState } from "react";
import { SkillsView, defaultSkillFilters } from "../skills";
import type { ApiClient } from "../../api";
import type { PlatformMode } from "../../model";
import type { ServiceTab } from "../../app/navigation/console-location";
import type { MarketplaceFilters } from "./model";
import { MarketplaceEntryView } from "./marketplace-entry";
import { MarketplaceListView } from "./marketplace-list";

type Props = {
  api: ApiClient;
  kind: "mcp" | "skill";
  skillId?: string;
  onSelectSkill: (id?: string) => void;
  onKindChange: (kind: "mcp" | "skill") => void;
  platformMode?: PlatformMode;
  selectedId?: string;
  filters: MarketplaceFilters;
  onFiltersChange: (filters: MarketplaceFilters) => void;
  onSelect: (id?: string) => void;
  onOpenService: (id: string, tab?: ServiceTab) => void;
  onOpenRepository: (id: string) => void;
};

/** Keep list filters in the app while each view owns only its active request. */
export function MarketplaceView({ api, platformMode, selectedId, kind, skillId, onSelectSkill, onKindChange, filters, onFiltersChange, onSelect, onOpenService, onOpenRepository }: Props) {
  const [skillFilters, setSkillFilters] = useState(defaultSkillFilters);
  if (kind === "skill" && skillId) return <SkillsView filters={skillFilters} onFiltersChange={setSkillFilters} repositoriesEnabled={platformMode?.capabilities.repositories} api={api} selectedId={skillId} onSelect={onSelectSkill} onOpenRepository={onOpenRepository} />;
  if (kind === "mcp" && selectedId) return <MarketplaceEntryView key={selectedId} api={api} platformMode={platformMode} selectedId={selectedId} onSelect={onSelect} onOpenService={onOpenService} onOpenRepository={onOpenRepository} />;
  return <PageTabGroup selectedIndex={kind === "skill" ? 1 : 0} onChange={(index) => onKindChange(index === 1 ? "skill" : "mcp")}>
    <PageTabBar label="能力类型"><Tab className={primaryTabClass}>MCP</Tab><Tab className={primaryTabClass}>Skills</Tab></PageTabBar>
    <PageTabPanels>
      <PageTabPanel className="flex flex-col"><MarketplaceListView api={api} filters={filters} onFiltersChange={onFiltersChange} onSelect={onSelect} onOpenService={onOpenService} /></PageTabPanel>
      <PageTabPanel className="flex flex-col"><SkillsView filters={skillFilters} onFiltersChange={setSkillFilters} repositoriesEnabled={platformMode?.capabilities.repositories} api={api} onSelect={onSelectSkill} onOpenRepository={onOpenRepository} /></PageTabPanel>
    </PageTabPanels>
  </PageTabGroup>;
}

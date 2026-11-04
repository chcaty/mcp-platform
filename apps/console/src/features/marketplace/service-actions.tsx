import type { ServiceTab } from "../../app/navigation/console-location";
import { Button } from "../../components/button";
import { marketStateLabel, serviceUsageActions, type MarketService } from "./model";

type OpenService = (id: string, tab?: ServiceTab) => void;

export function ServiceActions({ services, onOpen, legacy = false }: { services: MarketService[]; onOpen: OpenService; legacy?: boolean }) {
  return <div className="divide-y divide-border-subtle">{services.map((service) => {
    const actions = serviceUsageActions(service);
    return <div key={service.id} className="flex flex-wrap items-center justify-between gap-3 py-3 first:pt-0 last:pb-0">
      <div className="min-w-0"><strong className="break-all font-mono text-xs font-medium text-copy">{service.id}</strong>
        <p className="mt-1 text-xs text-muted">{marketStateLabel(service.observedState)}{!service.capabilities.known && " · 能力待确认"}</p>
      </div>
      <div className="flex flex-wrap gap-2">
        {actions.map((action, index) => <Button key={action.tab} size="sm" variant={index === 0 ? "primary" : "secondary"} onClick={() => onOpen(service.id, action.tab)}>{action.label}</Button>)}
        {legacy && <Button size="sm" onClick={() => onOpen(service.id)}>打开服务 · {service.id}</Button>}
        <Button size="sm" onClick={() => onOpen(service.id, "connection")}>连接信息</Button>
        <Button size="sm" onClick={() => onOpen(service.id, "declarations")}>服务检查</Button>
      </div>
    </div>;
  })}</div>;
}

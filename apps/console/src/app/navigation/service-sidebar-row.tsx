import { cx } from "../../lib/classnames";
import { serviceItemState, type ServiceItem } from "./service-discovery";
import { ServiceCapabilityIcon, serviceOriginLabel, serviceStatusLabel, sidebarIconClass, sidebarItemClass, statusDotClass } from "./sidebar-presenters";

export function ServiceSidebarRow({ item, selected, collapsed, onSelect }: {
  item: ServiceItem;
  selected: boolean;
  collapsed: boolean;
  onSelect: (id: string) => void;
}) {
  const status = serviceItemState(item);
  const origin = item.catalog?.origins[0]?.type;
  const conflict = Boolean(item.catalog?.conflicts.length);
  const statusTextClass = conflict || status === "error" ? "text-danger"
    : status === "connected" ? "text-success"
      : status === "starting" || status === "degraded" ? "text-warning" : "text-muted";

  return <button
    className={cx(
      sidebarItemClass,
      collapsed && "mx-auto mb-0 !min-h-10 !w-10 justify-center p-1",
      selected && "service-sidebar-item--selected text-ink shadow-sm",
      conflict && "border-warning-border",
    )}
    onClick={() => onSelect(item.id)}
    aria-current={selected ? "true" : undefined}
    title={collapsed ? `${item.displayName} · ${serviceStatusLabel(status, conflict)}` : item.catalog?.conflicts[0]}
  >
    <span className={cx(sidebarIconClass, "service-sidebar-item__icon relative", selected && "text-accent")}>
      <ServiceCapabilityIcon
        id={item.id}
        displayName={item.displayName}
        tools={item.live?.tools ?? item.catalog?.capabilities?.tools}
        resources={item.live?.resources ?? item.catalog?.capabilities?.resources}
        origin={origin}
        transport={item.live?.config.transport}
      />
      {collapsed && <span className={cx("absolute -bottom-0.5 -right-0.5 size-2.5 rounded-full border-2 border-surface", statusDotClass(status, conflict))} />}
    </span>
    {!collapsed && <>
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex min-w-0 items-center justify-between gap-2">
          <strong className="truncate text-[13px] font-medium leading-5">{item.displayName}</strong>
          <span className={cx("inline-flex flex-none items-center gap-1 text-[10px] leading-4", statusTextClass)}>
            <span className={cx("size-1.5 rounded-full", statusDotClass(status, conflict))} />
            {serviceStatusLabel(status, conflict)}
          </span>
        </span>
        <small className="flex min-w-0 items-center gap-1.5 text-[11px] leading-4 text-muted">
          <span className="truncate font-mono">{item.id}</span>
          {origin && <em className="flex-none rounded bg-surface-muted px-1 py-0.5 text-xs not-italic leading-none">{serviceOriginLabel[origin]}</em>}
        </small>
      </span>
    </>}
  </button>;
}

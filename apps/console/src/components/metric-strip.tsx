import type { ReactNode } from "react";
import { cx } from "../lib/classnames";

export type Metric = {
  label: string;
  value: ReactNode;
  valueClassName?: string;
  title?: string;
};

/** Comparable values on the page canvas, without a separate card per value. */
export function MetricStrip({ items, label, className, live = false, bordered = true }: {
  items: readonly [Metric, Metric, Metric] | readonly [Metric, Metric, Metric, Metric];
  label: string;
  className?: string;
  live?: boolean;
  bordered?: boolean;
}) {
  const threeColumns = items.length === 3;
  return <dl className={cx("grid gap-y-4", threeColumns ? "grid-cols-3" : "grid-cols-2 sm:grid-cols-4", bordered && "border-y border-border py-4", className)} aria-label={label} role={live ? "status" : undefined}>
    {items.map((item, index) => <div key={item.label} className={cx(
      "min-w-0 px-4",
      (threeColumns ? index < 2 : index % 2 === 0) && "border-r border-border-subtle",
      !threeColumns && index === 1 && "sm:border-r sm:border-border-subtle",
    )}>
      <dt className="text-xs font-medium text-copy">{item.label}</dt>
      <dd className={cx("mt-1 truncate font-semibold", item.valueClassName ?? "text-xl text-ink")} title={item.title}>{item.value}</dd>
    </div>)}
  </dl>;
}

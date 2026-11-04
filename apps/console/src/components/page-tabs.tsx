import type { ReactNode } from "react";
import { TabGroup, TabList, TabPanel, TabPanels } from "@headlessui/react";
import { cx } from "../lib/classnames";

export const primaryTabListClass = "primary-tab-list flex flex-none gap-5 overflow-x-auto border-b border-border-subtle bg-transparent pb-2";
export const primaryTabClass = "group relative inline-flex min-h-10 flex-none items-center gap-2 rounded-none border-0 bg-transparent px-1 text-[13px] font-medium text-copy transition-colors hover:text-ink after:absolute after:inset-x-0 after:bottom-[-9px] after:h-0.5 after:rounded-full after:bg-transparent after:transition-colors data-focus:text-ink data-selected:text-accent data-selected:after:bg-accent";
export const primaryTabCountClass = "min-w-5 rounded-full bg-surface-muted px-1 text-center text-xs leading-5 text-muted tabular-nums group-data-selected:bg-accent-soft group-data-selected:text-accent";

/** First-level page navigation. Inner result/view toggles keep their own controls. */
export function PageTabGroup({ children, className, selectedIndex, onChange }: {
  children: ReactNode;
  className?: string;
  selectedIndex?: number;
  onChange?: (index: number) => void;
}) {
  return <TabGroup className={cx("flex min-h-0 min-w-0 flex-1 flex-col", className)} selectedIndex={selectedIndex} onChange={onChange}>{children}</TabGroup>;
}

export function PageTabBar({ label, children, className }: { label: string; children: ReactNode; className?: string }) {
  return <TabList className={cx("mb-4", primaryTabListClass, className)} aria-label={label}>{children}</TabList>;
}

export function PageTabPanels({ children, className }: { children: ReactNode; className?: string }) {
  return <TabPanels className={cx("min-h-0 flex-1", className)}>{children}</TabPanels>;
}

export function PageTabPanel({ children, className }: { children: ReactNode; className?: string }) {
  return <TabPanel className={cx("h-full overflow-auto outline-none", className)}>{children}</TabPanel>;
}

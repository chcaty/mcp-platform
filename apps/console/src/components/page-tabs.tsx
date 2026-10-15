import type { ReactNode } from "react";
import { TabGroup, TabList, TabPanel, TabPanels } from "@headlessui/react";
import { cx, primaryTabListClass } from "./common";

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

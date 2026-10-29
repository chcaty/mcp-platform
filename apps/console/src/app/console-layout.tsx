import { Fragment, useCallback, useEffect, useRef, useState, type CSSProperties, type ReactNode } from "react";
import { Dialog, DialogPanel, Transition, TransitionChild } from "@headlessui/react";
import { cx } from "../components/common";
import { clampSidebarWidth, DEFAULT_SIDEBAR_WIDTH, SidebarResizer } from "./navigation/sidebar-resizer";
import { readPreference, writePreference } from "../lib/preferences";

export function useConsoleLayout() {
  const [mobileOpen, setMobileOpen] = useState(false);
  const [sidebarCollapsed, setSidebarCollapsed] = useState(() => readPreference("mcp-sidebar-collapsed") === "true");
  const [sidebarWidth, setSidebarWidth] = useState(() => {
    const saved = Number(readPreference("mcp-sidebar-width"));
    return Number.isFinite(saved) && saved > 0 ? clampSidebarWidth(saved) : DEFAULT_SIDEBAR_WIDTH;
  });
  const layoutRef = useRef<HTMLDivElement>(null);

  useEffect(() => writePreference("mcp-sidebar-collapsed", String(sidebarCollapsed)), [sidebarCollapsed]);
  useEffect(() => writePreference("mcp-sidebar-width", String(sidebarWidth)), [sidebarWidth]);
  const toggleSidebar = useCallback(() => setSidebarCollapsed((current) => !current), []);
  const resizeSidebar = useCallback((width: number) => {
    const next = clampSidebarWidth(width);
    setSidebarWidth(next);
  }, []);

  return { mobileOpen, setMobileOpen, sidebarCollapsed, sidebarWidth, layoutRef, toggleSidebar, resizeSidebar };
}

type ConsoleLayoutState = ReturnType<typeof useConsoleLayout>;

export function ConsoleLayout({ layout, sidebar, children }: {
  layout: ConsoleLayoutState;
  sidebar: (collapsed: boolean, onToggle?: () => void, mobile?: boolean) => ReactNode;
  children: ReactNode;
}) {
  const { mobileOpen, setMobileOpen, sidebarCollapsed, sidebarWidth, layoutRef, toggleSidebar, resizeSidebar } = layout;
  return <div ref={layoutRef} className="min-h-full bg-canvas" style={{ "--sidebar-current-w": `${sidebarWidth}px` } as CSSProperties}>
    <a href="#main-content" className="fixed left-3 top-3 z-[calc(var(--ui-z-modal)+1)] -translate-y-20 rounded-control bg-accent px-3 py-2 text-sm font-medium text-[var(--ui-text-inverse)] shadow-float transition-transform focus:translate-y-0 motion-reduce:transition-none">跳到主要内容</a>
    <aside id="console-sidebar" className={cx("fixed inset-y-0 left-0 z-[var(--ui-z-header)] hidden border-r border-border-subtle bg-surface transition-[width] duration-200 motion-reduce:transition-none lg:block", sidebarCollapsed ? "w-[var(--sidebar-collapsed-w)]" : "w-[var(--sidebar-current-w)]")}>{sidebar(sidebarCollapsed, toggleSidebar)}{!sidebarCollapsed && <SidebarResizer width={sidebarWidth} rootRef={layoutRef} onChange={resizeSidebar} />}</aside>
    <Transition show={mobileOpen} as={Fragment}><Dialog onClose={setMobileOpen} className="relative z-[var(--ui-z-modal)]">
      <TransitionChild enter="transition-opacity duration-200" enterFrom="opacity-0" enterTo="opacity-100" leave="transition-opacity duration-150" leaveFrom="opacity-100" leaveTo="opacity-0"><div className="fixed inset-0 bg-[var(--ui-overlay)]" /></TransitionChild>
      <TransitionChild enter="transition duration-200 motion-reduce:transition-none" enterFrom="-translate-x-full" enterTo="translate-x-0" leave="transition duration-150 motion-reduce:transition-none" leaveFrom="translate-x-0" leaveTo="-translate-x-full"><DialogPanel className="fixed inset-y-0 left-0 w-[min(var(--roster-w),calc(100vw-32px))] bg-surface shadow-overlay">{sidebar(false, () => setMobileOpen(false), true)}</DialogPanel></TransitionChild>
    </Dialog></Transition>
    <main id="console-main" className={cx("min-h-screen bg-canvas transition-[padding] duration-200 motion-reduce:transition-none lg:h-screen lg:overflow-hidden", sidebarCollapsed ? "lg:pl-[var(--sidebar-collapsed-w)]" : "lg:pl-[var(--sidebar-current-w)]")}>{children}</main>
  </div>;
}

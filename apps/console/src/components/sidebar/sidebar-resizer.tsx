import { useEffect, useRef, type RefObject } from "react";
import { GripVertical } from "lucide-react";

export const DEFAULT_SIDEBAR_WIDTH = 260;
export const MIN_SIDEBAR_WIDTH = 220;
export const MAX_SIDEBAR_WIDTH = 420;

export const clampSidebarWidth = (width: number) => Math.min(MAX_SIDEBAR_WIDTH, Math.max(MIN_SIDEBAR_WIDTH, width));

type Drag = { pointerId: number; startX: number; startWidth: number; width: number; previousUserSelect: string };

export function SidebarResizer({ width, rootRef, onChange }: {
  width: number;
  rootRef: RefObject<HTMLDivElement | null>;
  onChange: (width: number) => void;
}) {
  const drag = useRef<Drag | null>(null);

  const clearDrag = () => {
    if (!drag.current) return;
    document.body.style.userSelect = drag.current.previousUserSelect;
    delete rootRef.current?.dataset.sidebarResizing;
    drag.current = null;
  };

  useEffect(() => () => {
    if (drag.current) {
      rootRef.current?.style.setProperty("--sidebar-current-w", `${width}px`);
      clearDrag();
    }
  }, [rootRef, width]);

  return <div
    role="separator"
    aria-label="调整侧边栏宽度"
    aria-orientation="vertical"
    aria-controls="console-sidebar"
    aria-valuemin={MIN_SIDEBAR_WIDTH}
    aria-valuemax={MAX_SIDEBAR_WIDTH}
    aria-valuenow={width}
    tabIndex={0}
    title="拖动调整侧边栏宽度，双击恢复默认"
    className="group absolute inset-y-0 -right-1 z-10 w-2 cursor-col-resize touch-none outline-none"
    onPointerDown={(event) => {
      if (!event.isPrimary || event.button !== 0) return;
      event.preventDefault();
      drag.current = { pointerId: event.pointerId, startX: event.clientX, startWidth: width, width, previousUserSelect: document.body.style.userSelect };
      document.body.style.userSelect = "none";
      if (rootRef.current) rootRef.current.dataset.sidebarResizing = "";
      event.currentTarget.setPointerCapture(event.pointerId);
    }}
    onPointerMove={(event) => {
      const current = drag.current;
      if (!current || current.pointerId !== event.pointerId) return;
      current.width = clampSidebarWidth(Math.round(current.startWidth + event.clientX - current.startX));
      rootRef.current?.style.setProperty("--sidebar-current-w", `${current.width}px`);
      event.currentTarget.setAttribute("aria-valuenow", String(current.width));
    }}
    onPointerUp={(event) => {
      if (drag.current?.pointerId !== event.pointerId) return;
      const nextWidth = drag.current.width;
      clearDrag();
      onChange(nextWidth);
    }}
    onPointerCancel={() => {
      rootRef.current?.style.setProperty("--sidebar-current-w", `${width}px`);
      clearDrag();
    }}
    onLostPointerCapture={() => {
      if (!drag.current) return;
      rootRef.current?.style.setProperty("--sidebar-current-w", `${width}px`);
      clearDrag();
    }}
    onDoubleClick={() => onChange(DEFAULT_SIDEBAR_WIDTH)}
    onKeyDown={(event) => {
      const nextWidth = event.key === "ArrowLeft" ? width - 10
        : event.key === "ArrowRight" ? width + 10
          : event.key === "Home" ? MIN_SIDEBAR_WIDTH
            : event.key === "End" ? MAX_SIDEBAR_WIDTH : null;
      if (nextWidth === null) return;
      event.preventDefault();
      onChange(clampSidebarWidth(nextWidth));
    }}
  >
    <span aria-hidden="true" className="absolute inset-y-0 left-1/2 w-px -translate-x-1/2 bg-transparent transition-colors group-hover:bg-accent group-focus-visible:bg-accent" />
    <span aria-hidden="true" className="absolute left-1/2 top-1/2 grid h-9 w-4 -translate-x-1/2 -translate-y-1/2 place-items-center rounded-full border border-border bg-surface text-muted shadow-sm transition-colors group-hover:border-accent group-hover:text-accent group-focus-visible:border-accent group-focus-visible:text-accent"><GripVertical size={12} /></span>
  </div>;
}

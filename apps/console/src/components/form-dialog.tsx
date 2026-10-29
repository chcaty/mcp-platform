import type { ElementType, ReactNode } from "react";
import { Dialog, DialogBackdrop, DialogPanel, DialogTitle } from "@headlessui/react";
import { X } from "lucide-react";
import { cx } from "./common";

export function FormDialog({ open, onClose, icon: Icon, eyebrow, title, description, headerActions, children, footer, panelClassName, bodyClassName, closeLabel = "关闭弹窗" }: {
  open: boolean;
  onClose: () => void;
  icon?: ElementType;
  eyebrow?: ReactNode;
  title: ReactNode;
  description?: ReactNode;
  headerActions?: ReactNode;
  children: ReactNode;
  footer?: ReactNode;
  panelClassName?: string;
  bodyClassName?: string;
  closeLabel?: string;
}) {
  return <Dialog open={open} onClose={onClose} className="relative z-[var(--ui-z-modal)]">
    <DialogBackdrop transition className="fixed inset-0 bg-[var(--ui-overlay)] backdrop-blur-[1px] transition-opacity duration-150 data-closed:opacity-0 motion-reduce:transition-none" />
    <div className="fixed inset-0 grid place-items-center overflow-y-auto p-5 max-sm:p-3">
      <DialogPanel transition className={cx("flex max-h-[calc(100vh-40px)] w-full max-w-xl flex-col overflow-hidden rounded-overlay border border-border-subtle bg-[var(--ui-surface-overlay)] shadow-overlay transition-[opacity,transform] duration-150 data-closed:translate-y-1 data-closed:scale-[0.99] data-closed:opacity-0 motion-reduce:transition-none", panelClassName)}>
        <header className="flex items-start gap-2.5 border-b border-border-subtle px-5 py-3.5 max-sm:px-4">
          {Icon && <span className="mt-0.5 grid size-7 flex-none place-items-center text-muted"><Icon aria-hidden="true" size={16} /></span>}
          <div className="min-w-0 flex-1">
            {eyebrow && <div className="section-kicker">{eyebrow}</div>}
            <DialogTitle className="text-[15px] font-semibold leading-5 text-ink">{title}</DialogTitle>
            {description && <div className="mt-1 text-xs leading-[18px] text-copy">{description}</div>}
          </div>
          <div className="flex flex-none items-center gap-2">
            {headerActions}
            <button type="button" className="grid size-8 place-items-center rounded-ui border-0 bg-transparent text-muted hover:bg-surface-muted hover:text-ink" onClick={onClose} aria-label={closeLabel}><X aria-hidden="true" size={16} /></button>
          </div>
        </header>
        <div className={cx("min-h-0 flex-1 overflow-y-auto overscroll-contain px-5 py-4 max-sm:px-4", bodyClassName)}>{children}</div>
        {footer && <footer className="flex flex-wrap items-center justify-end gap-2 border-t border-border-subtle bg-surface-subtle px-5 py-3 max-sm:px-4">{footer}</footer>}
      </DialogPanel>
    </div>
  </Dialog>;
}

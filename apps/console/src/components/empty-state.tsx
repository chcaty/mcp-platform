import type { ElementType, ReactNode } from "react";
import { cx } from "../lib/classnames";

export function EmptyState({ icon: Icon, title, text, action, className }: {
  icon?: ElementType;
  title: string;
  text?: string;
  action?: ReactNode;
  className?: string;
}) {
  return <div className={cx("empty-state", className)}>
    {Icon && <span className="empty-state__icon"><Icon aria-hidden="true" size={20} /></span>}
    <strong>{title}</strong>
    {text && <p>{text}</p>}
    {action && <div className="empty-state__actions">{action}</div>}
  </div>;
}

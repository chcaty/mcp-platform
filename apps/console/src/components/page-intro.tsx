import type { ReactNode } from "react";
import { cx } from "../lib/classnames";

export function PageIntro({ eyebrow, title, description, actions, leading, compact, className, id }: {
  eyebrow?: ReactNode;
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  leading?: ReactNode;
  compact?: boolean;
  className?: string;
  id?: string;
}) {
  return <header id={id} className={cx("flex min-w-0 justify-between", compact ? "flex-wrap items-center gap-3" : "items-start gap-5 max-sm:flex-col", className)}>
    <div className={cx("flex min-w-0 items-start gap-3", compact && "min-w-40 flex-1")}>
      {leading && <div className="flex-none">{leading}</div>}
      <div className="min-w-0">
        {eyebrow && <div className="section-kicker">{eyebrow}</div>}
        <h2 className={cx("break-words font-semibold text-ink", compact ? "text-lg leading-6" : "text-[22px] leading-[30px]")}>{title}</h2>
        {description && <div className="mt-1 max-w-[780px] text-[13px] leading-5 text-copy">{description}</div>}
      </div>
    </div>
    {actions && <div className={cx("flex flex-none flex-wrap items-center justify-end gap-2", !compact && "max-sm:w-full max-sm:[&>*]:flex-1")}>{actions}</div>}
  </header>;
}

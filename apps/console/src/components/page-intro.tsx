import type { ReactNode } from "react";
import { cx } from "../lib/classnames";

export function PageIntro({ eyebrow, title, description, actions, className, id }: {
  eyebrow?: ReactNode;
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  className?: string;
  id?: string;
}) {
  return <header id={id} className={cx("flex min-w-0 items-start justify-between gap-5 max-sm:flex-col", className)}>
    <div className="min-w-0">
      {eyebrow && <div className="section-kicker">{eyebrow}</div>}
      <h2 className="text-[22px] font-semibold leading-[30px] text-ink">{title}</h2>
      {description && <div className="mt-1 max-w-[780px] text-[13px] leading-5 text-copy">{description}</div>}
    </div>
    {actions && <div className="flex flex-none flex-wrap items-center justify-end gap-2 max-sm:w-full max-sm:[&>*]:flex-1">{actions}</div>}
  </header>;
}

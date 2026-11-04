import type { ReactNode } from "react";
import { cx } from "../lib/classnames";

/** Summary row used by managed repositories, external services and publications. */
export function EntityCard({ eyebrow, title, description, actions, meta, className }: {
  eyebrow?: ReactNode;
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  meta?: ReactNode;
  className?: string;
}) {
  return <article className={cx("panel entity-card", className)}>
    <div className="panel-heading">
      <div className="entity-card__identity">
        {eyebrow && <div className="section-kicker">{eyebrow}</div>}
        <h2>{title}</h2>
        {description && <div className="entity-card__description">{description}</div>}
      </div>
      {actions && <div className="repo-actions entity-card__actions">{actions}</div>}
    </div>
    {meta && <div className="repo-state entity-card__meta">{meta}</div>}
  </article>;
}

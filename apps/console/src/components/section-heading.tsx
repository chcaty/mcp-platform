import type { ReactNode } from "react";
import { cx } from "../lib/classnames";

export function SectionHeading({ eyebrow, title, description, aside, className, level = 2 }: {
  eyebrow?: ReactNode;
  title: ReactNode;
  description?: ReactNode;
  aside?: ReactNode;
  className?: string;
  level?: 2 | 3;
}) {
  const Heading = level === 2 ? "h2" : "h3";
  return <div className={cx("section-heading", className)}>
    <div className="section-heading__text">
      {eyebrow && <span className="section-kicker">{eyebrow}</span>}
      <Heading>{title}</Heading>
      {description && <p>{description}</p>}
    </div>
    {aside && <div className="section-heading__aside">{aside}</div>}
  </div>;
}

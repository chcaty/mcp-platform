import type { ReactNode } from "react";
import { Button } from "./button";
import { cx } from "../lib/classnames";

/** Owners decide page boundaries; this component only presents navigation. */
export function Pagination({ summary, label, onPrevious, onNext, previousDisabled, nextDisabled, className }: {
  summary: ReactNode;
  label: string;
  onPrevious: () => void;
  onNext: () => void;
  previousDisabled: boolean;
  nextDisabled: boolean;
  className?: string;
}) {
  return <nav aria-label={label} className={cx("flex flex-wrap items-center gap-3 text-xs text-muted", className)}>
    <div className="flex flex-wrap items-center gap-2">{summary}</div>
    <div className="flex items-center gap-2">
      <Button size="sm" disabled={previousDisabled} onClick={onPrevious}>上一页</Button>
      <Button size="sm" disabled={nextDisabled} onClick={onNext}>下一页</Button>
    </div>
  </nav>;
}

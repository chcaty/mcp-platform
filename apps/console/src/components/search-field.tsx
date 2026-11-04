import type { InputHTMLAttributes, ReactNode } from "react";
import { Search, X } from "lucide-react";
import { Button } from "./button";
import { cx } from "../lib/classnames";

type SearchFieldProps = Omit<InputHTMLAttributes<HTMLInputElement>, "className" | "size" | "children"> & {
  label: string;
  size?: "md" | "sm";
  className?: string;
  onClear?: () => void;
  clearLabel?: string;
  children?: ReactNode;
};

export function SearchField({ label, size = "md", className, onClear, clearLabel = "清除搜索", children, ...input }: SearchFieldProps) {
  return <div role="search" className={cx("flex min-w-0 items-center gap-2 rounded-control border border-border bg-surface pl-3 pr-1 text-muted focus-within:border-border-strong focus-within:ring-2 focus-within:ring-accent/20", size === "sm" ? "h-8" : "h-10", className)}>
    <Search aria-hidden="true" size={size === "sm" ? 14 : 16} className="flex-none" />
    <input type="text" {...input} aria-label={label} className="h-full min-h-0 min-w-0 flex-1 border-0 bg-transparent p-0 text-[13px] text-ink outline-none" />
    {onClear && Boolean(input.value) && <Button variant="ghost" size="xs" iconOnly className="flex-none" onClick={onClear} disabled={input.disabled} aria-label={clearLabel} title={clearLabel}><X aria-hidden="true" size={14} /></Button>}
    {children}
  </div>;
}

import { Description, Field, Label, Switch } from "@headlessui/react";
import { cx } from "../lib/classnames";

export function ToggleField({ checked, onChange, label, description, disabled, className }: {
  checked: boolean;
  onChange: (checked: boolean) => void;
  label: string;
  description?: string;
  disabled?: boolean;
  className?: string;
}) {
  return <Field className={cx("flex min-w-0 gap-3", description ? "items-start" : "items-center", className)} disabled={disabled}>
    <span className="flex min-w-0 flex-1 flex-col gap-0.5">
      <Label className="flex min-h-8 w-full cursor-pointer items-center text-[13px] font-medium leading-5 text-ink">{label}</Label>
      {description && <Description className="text-xs leading-[18px] text-muted">{description}</Description>}
    </span>
    <Switch checked={checked} onChange={onChange} className={cx(
      "inline-flex h-5 w-9 flex-none cursor-pointer items-center rounded-full border p-0.5 transition-[background-color,border-color,box-shadow] duration-200 disabled:cursor-not-allowed disabled:opacity-60 motion-reduce:transition-none",
      description && "mt-0.5",
      checked ? "border-accent bg-accent shadow-sm" : "border-border-strong bg-surface-strong hover:border-accent/40",
    )}>
      <span aria-hidden="true" className={cx("size-4 rounded-full bg-white shadow-sm transition-transform duration-200 motion-reduce:transition-none", checked ? "translate-x-4" : "translate-x-0")} />
    </Switch>
  </Field>;
}

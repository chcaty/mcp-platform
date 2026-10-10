import type { ElementType, ReactNode } from "react";
import { Description, Field, Label, Listbox, ListboxButton, ListboxOption, ListboxOptions, Switch } from "@headlessui/react";
import { Check, ChevronDown } from "lucide-react";
import type { ServerSnapshot } from "../model";

export const cx = (...values: Array<string | false | null | undefined>) => values.filter(Boolean).join(" ");

/**
 * Copy text to the clipboard.
 *
 * `navigator.clipboard` only exists in a secure context, and the console is
 * routinely reached over plain HTTP on an internal address, where the whole API
 * is undefined. The legacy textarea + `execCommand("copy")` path keeps the copy
 * buttons working there instead of failing silently.
 */
export async function copyText(text: string): Promise<boolean> {
  if (!text) return false;
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch { /* permission denied or insecure context: fall through */ }
  try {
    const area = document.createElement("textarea");
    area.value = text;
    area.setAttribute("readonly", "");
    area.style.position = "fixed";
    area.style.top = "-1000px";
    area.style.opacity = "0";
    document.body.appendChild(area);
    area.select();
    area.setSelectionRange(0, text.length);
    const copied = document.execCommand("copy");
    document.body.removeChild(area);
    return copied;
  } catch {
    return false;
  }
}

/** Shared first-level navigation used by service, repository and settings pages. */
export const primaryTabListClass = "primary-tab-list flex flex-none gap-5 overflow-x-auto border-b border-border bg-transparent px-1";
export const primaryTabClass = "relative inline-flex min-h-10 flex-none items-center gap-1.5 border-0 bg-transparent px-0 text-xs font-medium text-copy outline-none transition-colors after:absolute after:inset-x-0 after:bottom-0 after:h-px after:origin-center after:scale-x-0 after:bg-ink after:transition-transform hover:text-ink data-focus:text-ink data-focus:after:scale-x-100 data-selected:text-ink data-selected:after:scale-x-100";
export const primaryTabCountClass = "min-w-4 rounded-full bg-surface-strong px-1 text-center text-[10px] leading-4 text-muted tabular-nums";

export function SelectControl<T extends string>({ value, options, onChange, disabled, ariaLabel, id, className }: {
  value: T;
  options: ReadonlyArray<{ value: T; label: string }>;
  onChange: (value: T) => void;
  disabled?: boolean;
  ariaLabel: string;
  id?: string;
  className?: string;
}) {
  const selected = options.find((option) => option.value === value);
  return <Listbox value={value} onChange={onChange} disabled={disabled}>
    <div className={cx("relative", className)}>
      <ListboxButton id={id} aria-label={ariaLabel} className="group inline-flex h-10 w-full items-center justify-between gap-2 rounded-control border border-border bg-surface px-3 text-left text-[13px] text-ink outline-none transition-[border-color,box-shadow,background-color] hover:border-border-strong data-disabled:cursor-not-allowed data-disabled:opacity-60 data-focus:border-border-strong data-focus:ring-2 data-focus:ring-accent/30"><span className="truncate">{selected?.label ?? value}</span><ChevronDown aria-hidden="true" className="flex-none text-muted transition-transform group-data-open:rotate-180 motion-reduce:transition-none" size={15} /></ListboxButton>
      <ListboxOptions anchor="bottom start" className="z-[var(--ui-z-dropdown)] mt-1 max-h-64 w-[var(--button-width)] overflow-x-hidden overflow-y-auto rounded-overlay border border-border bg-[var(--ui-surface-overlay)] p-1 shadow-float outline-none">
        {options.map((option) => <ListboxOption key={option.value} value={option.value} className="flex min-h-9 cursor-pointer items-center justify-between gap-2 rounded-ui px-3 text-[13px] text-copy data-disabled:cursor-not-allowed data-disabled:opacity-50 data-focus:bg-surface-muted data-focus:text-ink data-selected:bg-surface-muted data-selected:text-ink">
          {({ selected: isSelected }) => <><span className="min-w-0 truncate">{option.label}</span>{isSelected && <Check aria-hidden="true" className="flex-none" size={15} />}</>}
        </ListboxOption>)}
      </ListboxOptions>
    </div>
  </Listbox>;
}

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
      <Label className="cursor-pointer text-[13px] font-medium leading-5 text-ink">{label}</Label>
      {description && <Description className="text-xs leading-[18px] text-muted">{description}</Description>}
    </span>
    <Switch checked={checked} onChange={onChange} className={cx(
      "inline-flex h-5 w-9 flex-none cursor-pointer items-center rounded-full border p-0.5 outline-none transition-[background-color,border-color,box-shadow] duration-200 disabled:cursor-not-allowed disabled:opacity-60 focus-visible:ring-2 focus-visible:ring-accent/30 motion-reduce:transition-none",
      description && "mt-0.5",
      checked ? "border-accent bg-accent shadow-sm" : "border-border-strong bg-surface-strong hover:border-accent/40",
    )}>
      <span aria-hidden="true" className={cx("size-4 rounded-full bg-white shadow-sm transition-transform duration-200 motion-reduce:transition-none", checked ? "translate-x-4" : "translate-x-0")} />
    </Switch>
  </Field>;
}

export function StatusBadge({ status }: { status: ServerSnapshot["status"] }) {
  const labels = { connected: "已连接", error: "异常", disabled: "已停用" };
  const colors = status === "error" ? "text-danger" : status === "disabled" ? "text-muted" : "text-copy";
  const dot = status === "connected" ? "bg-success" : status === "error" ? "bg-danger" : "bg-disabled";
  return <span className={`inline-flex items-center gap-2 text-xs font-medium ${colors}`}><span className={`size-2 flex-none rounded-full ${dot}`} />{labels[status]}</span>;
}

export function EmptyState({ icon: Icon, title, text, action }: { icon: ElementType; title: string; text: string; action?: ReactNode }) {
  return <div className="flex min-h-72 flex-col items-center justify-center rounded-card border border-border bg-surface p-8 text-center text-copy shadow-card [&_.secondary-button]:mt-4"><span className="mb-4 grid size-12 flex-none place-items-center rounded-ui border border-border-subtle bg-surface-muted text-copy"><Icon aria-hidden="true" size={22} /></span><strong className="text-sm font-medium text-ink">{title}</strong><p className="mt-2 max-w-[520px] text-[13px] leading-5">{text}</p>{action}</div>;
}

export function SelectBox<T extends { name?: string; uri?: string; title?: string }>({ value, options, onChange, placeholder }:
  { value?: T; options: T[]; onChange: (value: T) => void; placeholder: string }) {
  return <Listbox value={value} onChange={onChange}>
    <div className="relative">
      <ListboxButton className="inline-flex h-10 min-w-44 max-w-64 items-center justify-between gap-2 rounded-control border border-border bg-transparent px-3 text-left text-[13px] font-medium text-ink hover:border-border-strong hover:bg-surface-muted"><span className="truncate">{value?.title ?? value?.name ?? value?.uri ?? placeholder}</span><ChevronDown size={16} /></ListboxButton>
      <ListboxOptions anchor="bottom start" className="z-[var(--ui-z-dropdown)] mt-1 max-h-64 w-[var(--button-width)] overflow-auto rounded-overlay border border-border bg-[var(--ui-surface-overlay)] p-1 shadow-float outline-none">
        {options.map((option) => {
          const key = option.name ?? option.uri ?? "";
          const label = option.title ?? option.name ?? option.uri;
          return <ListboxOption key={key} value={option} className="flex min-w-0 items-center justify-between gap-2 rounded-ui px-3 py-2 text-[13px] text-copy data-focus:bg-surface-muted data-focus:text-ink data-selected:bg-surface-muted data-selected:text-ink">
            {({ selected }) => <><span className="min-w-0 flex-1 truncate" title={label}>{label}</span>{selected && <Check className="flex-none" size={16} />}</>}
          </ListboxOption>;
        })}
      </ListboxOptions>
    </div>
  </Listbox>;
}

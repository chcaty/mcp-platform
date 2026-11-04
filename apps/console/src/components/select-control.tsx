import { Listbox, ListboxButton, ListboxOption, ListboxOptions } from "@headlessui/react";
import { Check, ChevronDown } from "lucide-react";
import { cx } from "../lib/classnames";

export function SelectControl<T extends string>({ value, options, onChange, disabled, ariaLabel, id, className, placeholder }: {
  value: T;
  options: ReadonlyArray<{ value: T; label: string }>;
  onChange: (value: T) => void;
  disabled?: boolean;
  ariaLabel: string;
  id?: string;
  className?: string;
  placeholder?: string;
}) {
  const selected = options.find((option) => option.value === value);
  return <Listbox value={value} onChange={onChange} disabled={disabled}>
    <div className={cx("relative", className)}>
      <ListboxButton id={id} aria-label={ariaLabel} className="group inline-flex h-10 w-full items-center justify-between gap-2 rounded-control border border-border bg-surface px-3 text-left text-[13px] text-ink transition-[border-color,box-shadow,background-color] hover:border-border-strong data-disabled:cursor-not-allowed data-disabled:opacity-60 data-focus:border-border-strong"><span className="truncate">{selected?.label ?? (value || placeholder)}</span><ChevronDown aria-hidden="true" className="flex-none text-muted transition-transform group-data-open:rotate-180 motion-reduce:transition-none" size={15} /></ListboxButton>
      <ListboxOptions anchor="bottom start" className="z-[var(--ui-z-dropdown)] mt-1 max-h-64 w-[var(--button-width)] overflow-x-hidden overflow-y-auto rounded-overlay border border-border bg-[var(--ui-surface-overlay)] p-1 shadow-float outline-none">
        {options.map((option) => <ListboxOption key={option.value} value={option.value} className="flex min-h-9 cursor-pointer items-center justify-between gap-2 rounded-ui px-3 text-[13px] text-copy data-disabled:cursor-not-allowed data-disabled:opacity-50 data-focus:bg-surface-muted data-focus:text-ink data-selected:bg-surface-muted data-selected:text-ink">
          {({ selected: isSelected }) => <><span className="min-w-0 truncate" title={option.label}>{option.label}</span>{isSelected && <Check aria-hidden="true" className="flex-none" size={15} />}</>}
        </ListboxOption>)}
      </ListboxOptions>
    </div>
  </Listbox>;
}

import { Button as HeadlessButton, type ButtonProps as HeadlessButtonProps } from "@headlessui/react";
import { cx } from "../lib/classnames";

type Style = { variant?: "primary" | "secondary" | "text" | "ghost" | "icon"; size?: "md" | "sm" | "xs"; tone?: "default" | "danger"; iconOnly?: boolean };
export function buttonClass({ variant = "secondary", size, tone, iconOnly }: Style = {}, className?: string): string {
  return cx(`${variant}-button`, size === "sm" && "compact", size === "xs" && "tiny", (iconOnly || variant === "icon") && "button-icon-only", tone === "danger" && (variant === "primary" ? "danger-solid" : "danger"), className);
}

/** Shared styling for ordinary actions; form submissions explicitly set type="submit". */
export function Button({ variant, size, tone, iconOnly, className, ...props }: Omit<HeadlessButtonProps<"button">, "className"> & Style & { className?: string }) {
  return <HeadlessButton type="button" {...props} className={buttonClass({ variant, size, tone, iconOnly }, className)} />;
}

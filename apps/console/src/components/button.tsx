import { Button as HeadlessButton, type ButtonProps as HeadlessButtonProps } from "@headlessui/react";
import { cx } from "./common";

type Style = { variant?: "primary" | "secondary" | "text" | "icon"; size?: "md" | "sm"; tone?: "default" | "danger" };
export function buttonClass({ variant = "secondary", size, tone }: Style = {}, className?: string): string {
  return cx(`${variant}-button`, size === "sm" && "compact", tone === "danger" && (variant === "primary" ? "danger-solid" : "danger"), className);
}

/** Shared styling for ordinary actions; form submissions explicitly set type="submit". */
export function Button({ variant, size, tone, className, ...props }: Omit<HeadlessButtonProps<"button">, "className"> & Style & { className?: string }) {
  return <HeadlessButton {...props} className={buttonClass({ variant, size, tone }, className)} />;
}

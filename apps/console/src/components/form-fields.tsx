import { useId, type InputHTMLAttributes, type ReactNode, type TextareaHTMLAttributes } from "react";
import { cx } from "../lib/classnames";

type FieldBase = {
  label: ReactNode;
  hint?: ReactNode;
  indicator?: string;
  error?: ReactNode;
  className?: string;
};

type TextFieldProps = FieldBase & Omit<InputHTMLAttributes<HTMLInputElement>, "className"> & {
  inputClassName?: string;
};

/** Label, control and help text stay together so forms share one rhythm. */
export function TextField({ label, hint, indicator, error, className, inputClassName, ...input }: TextFieldProps) {
  const helpId = useId();
  const describedBy = [input["aria-describedby"], hint && `${helpId}-hint`, error && `${helpId}-error`].filter(Boolean).join(" ") || undefined;
  return <label className={cx("form-field", className)}>
    <span className="form-field__label">{label}{indicator && <span className="form-field__indicator">{indicator}</span>}</span>
    <input {...input} aria-describedby={describedBy} aria-invalid={Boolean(error) || input["aria-invalid"]} className={cx("form-field__control", inputClassName)} />
    {hint && <small id={`${helpId}-hint`} className="form-field__hint">{hint}</small>}
    {error && <small id={`${helpId}-error`} className="form-field__error">{error}</small>}
  </label>;
}

type TextAreaFieldProps = FieldBase & Omit<TextareaHTMLAttributes<HTMLTextAreaElement>, "className"> & {
  inputClassName?: string;
};

export function TextAreaField({ label, hint, indicator, error, className, inputClassName, ...input }: TextAreaFieldProps) {
  const helpId = useId();
  const describedBy = [input["aria-describedby"], hint && `${helpId}-hint`, error && `${helpId}-error`].filter(Boolean).join(" ") || undefined;
  return <label className={cx("form-field", className)}>
    <span className="form-field__label">{label}{indicator && <span className="form-field__indicator">{indicator}</span>}</span>
    <textarea {...input} aria-describedby={describedBy} aria-invalid={Boolean(error) || input["aria-invalid"]} className={cx("form-field__control form-field__control--area", inputClassName)} />
    {hint && <small id={`${helpId}-hint`} className="form-field__hint">{hint}</small>}
    {error && <small id={`${helpId}-error`} className="form-field__error">{error}</small>}
  </label>;
}

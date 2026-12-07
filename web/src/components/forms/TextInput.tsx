import type { ComponentProps } from "react";
import { NumericInput } from "./NumericInput";
import "./form-controls.css";

export function TextInput({
  className,
  stepsPerArrow,
  ...props
}: ComponentProps<"input"> & { stepsPerArrow?: number }) {
  const classes = ["text-input", className].filter(Boolean).join(" ");
  return props.type === "number" ? (
    <NumericInput
      {...props}
      stepsPerArrow={stepsPerArrow ?? 1}
      className={classes}
    />
  ) : (
    <input {...props} className={classes} />
  );
}

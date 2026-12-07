import type { ComponentProps } from "react";
import { NumericInput } from "./NumericInput";
import "./form-controls.css";

export function TextInput({ className, ...props }: ComponentProps<"input">) {
  const Input = props.type === "number" ? NumericInput : "input";
  return (
    <Input
      {...props}
      className={["text-input", className].filter(Boolean).join(" ")}
    />
  );
}

import type { AriaAttributes } from "react";
import { ResourceLimits } from "../../config/policies";
import { TextInput } from "./TextInput";

export function CpuField({
  value,
  min,
  onValueChange,
  ...inputProps
}: AriaAttributes & {
  id: string;
  value: number;
  min: number;
  onValueChange: (value: number) => void;
}) {
  return (
    <TextInput
      {...inputProps}
      type="number"
      min={min}
      max={ResourceLimits.MaxCPU}
      step="any"
      required
      value={Number.isNaN(value) ? "" : value}
      onChange={(event) => onValueChange(event.currentTarget.valueAsNumber)}
    />
  );
}

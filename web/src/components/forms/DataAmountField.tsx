import { useState, type AriaAttributes } from "react";
import { Select } from "./Select";
import { TextInput } from "./TextInput";
import "./data-amount-field.css";

const allUnits = ["MiB", "GiB", "TiB"] as const;
export type DataAmountUnit = (typeof allUnits)[number];
const mibPerUnit: Record<DataAmountUnit, number> = {
  MiB: 1,
  GiB: 1024,
  TiB: 1024 ** 2,
};

/** Value and limits are always expressed in MiB, regardless of display unit. */
export function DataAmountField({
  value,
  min,
  max,
  onValueChange,
  unitLabel,
  allowedUnits = allUnits,
  ...inputProps
}: AriaAttributes & {
  id: string;
  value: number;
  min: number;
  max: number;
  onValueChange: (mib: number) => void;
  unitLabel: string;
  allowedUnits?: readonly [DataAmountUnit, ...DataAmountUnit[]];
}) {
  const [selectedUnit, setUnit] = useState<DataAmountUnit>(allowedUnits[0]);
  const unit = allowedUnits.includes(selectedUnit)
    ? selectedUnit
    : allowedUnits[0];
  const factor = mibPerUnit[unit];
  return (
    <div className="data-amount-field">
      <TextInput
        {...inputProps}
        type="number"
        required
        min={min / factor}
        max={max / factor}
        step={1 / factor}
        stepsPerArrow={factor}
        value={Number.isNaN(value) ? "" : value / factor}
        onChange={({ currentTarget }) => {
          const mib = currentTarget.valueAsNumber * factor;
          // Browsers shorten the decimal string after stepUp/stepDown. A
          // value on the native step grid denotes an integer number of MiB.
          onValueChange(
            currentTarget.validity.stepMismatch ? mib : Math.round(mib),
          );
        }}
      />
      <Select value={unit} onValueChange={setUnit} aria-label={unitLabel}>
        {allowedUnits.map((name) => (
          <option key={name} value={name}>
            {name}
          </option>
        ))}
      </Select>
    </div>
  );
}

import { useRef, type ComponentProps } from "react";
import { ChevronDown, ChevronUp } from "lucide-react";
import { useTranslation } from "react-i18next";
import "./numeric-input.css";

function stepValue(input: HTMLInputElement, direction: 1 | -1) {
  if (input.readOnly || input.matches(":disabled")) return;
  const before = input.value;
  if (input.step === "any") {
    // Native stepUp/stepDown do not support "any". Keep typed fractions
    // valid while moving by one unit from the current value.
    const next =
      (Number.isNaN(input.valueAsNumber) ? 0 : input.valueAsNumber) + direction;
    input.valueAsNumber = Math.min(
      input.max ? Number(input.max) : Infinity,
      Math.max(input.min ? Number(input.min) : -Infinity, next),
    );
  } else if (direction === 1) {
    input.stepUp();
  } else {
    input.stepDown();
  }
  if (input.value !== before)
    input.dispatchEvent(new Event("input", { bubbles: true }));
}

export function NumericInput({ onKeyDown, ...props }: ComponentProps<"input">) {
  const { t } = useTranslation();
  const wrapper = useRef<HTMLSpanElement>(null);
  function click(direction: 1 | -1) {
    const input = wrapper.current?.querySelector("input");
    if (!input) return;
    input.focus();
    stepValue(input, direction);
  }
  const locked = props.disabled || props.readOnly;
  return (
    <span className="numeric-input" ref={wrapper}>
      <input
        {...props}
        type="number"
        onKeyDown={(event) => {
          onKeyDown?.(event);
          if (
            event.defaultPrevented ||
            (event.key !== "ArrowUp" && event.key !== "ArrowDown")
          )
            return;
          event.preventDefault();
          stepValue(event.currentTarget, event.key === "ArrowUp" ? 1 : -1);
        }}
      />
      <span className="numeric-input-arrows">
        <button
          type="button"
          tabIndex={-1}
          aria-label={t("common.increaseValue")}
          disabled={
            locked ||
            (props.max != null &&
              props.value != null &&
              props.value !== "" &&
              Number(props.value) >= Number(props.max))
          }
          onClick={() => click(1)}
        >
          <ChevronUp size={14} aria-hidden="true" />
        </button>
        <button
          type="button"
          tabIndex={-1}
          aria-label={t("common.decreaseValue")}
          disabled={
            locked ||
            (props.min != null &&
              props.value != null &&
              props.value !== "" &&
              Number(props.value) <= Number(props.min))
          }
          onClick={() => click(-1)}
        >
          <ChevronDown size={14} aria-hidden="true" />
        </button>
      </span>
    </span>
  );
}

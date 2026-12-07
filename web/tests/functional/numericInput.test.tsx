import { fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { expect, test } from "vitest";
import { TextInput } from "../../src/components/forms/TextInput";

test("numeric TextInput buttons and keys respect the field's step and bounds", () => {
  function Example() {
    const [value, setValue] = useState(0.5);
    return (
      <TextInput
        type="number"
        value={value}
        min={0.25}
        max={0.75}
        step={0.25}
        onChange={(event) => setValue(event.currentTarget.valueAsNumber)}
      />
    );
  }
  render(<Example />);
  const input = screen.getByRole<HTMLInputElement>("spinbutton");
  const up = screen.getByRole<HTMLButtonElement>("button", {
    name: "Increase value",
  });
  fireEvent.click(up);
  expect(input.valueAsNumber).toBe(0.75);
  expect(up.disabled).toBe(true);
  fireEvent.keyDown(input, { key: "ArrowDown" });
  expect(input.valueAsNumber).toBe(0.5);
});

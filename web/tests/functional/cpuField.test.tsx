import { fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { expect, test } from "vitest";
import { CpuField } from "../../src/components/forms/CpuField";

test("CPU arrows step by one core without invalidating typed fractions", () => {
  function Example() {
    const [value, setValue] = useState(1);
    return (
      <CpuField id="cpu" min={0.1} value={value} onValueChange={setValue} />
    );
  }
  render(<Example />);
  const input = screen.getByRole<HTMLInputElement>("spinbutton");
  fireEvent.click(screen.getByRole("button", { name: "Increase value" }));
  expect(input.valueAsNumber).toBe(2);
  fireEvent.keyDown(input, { key: "ArrowDown" });
  expect(input.valueAsNumber).toBe(1);
  for (const value of ["0.1", "0.2"]) {
    fireEvent.change(input, { target: { value } });
    fireEvent.keyDown(input, { key: "ArrowUp" });
    fireEvent.keyDown(input, { key: "ArrowDown" });
    expect(input.value).toBe(value);
  }
  fireEvent.change(input, { target: { value: "0.5" } });
  expect(input.checkValidity()).toBe(true);
  fireEvent.keyDown(input, { key: "ArrowUp" });
  expect(input.valueAsNumber).toBe(1.5);
  const down = screen.getByRole("button", { name: "Decrease value" });
  fireEvent.click(down);
  fireEvent.click(down);
  expect(input.valueAsNumber).toBe(0.1);
});

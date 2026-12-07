import { fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { expect, test, vi } from "vitest";
import { DataAmountField } from "../../src/components/forms/DataAmountField";

function Example() {
  const [value, setValue] = useState(512);
  return (
    <>
      <DataAmountField
        id="memory"
        allowedUnits={["MiB", "GiB"]}
        aria-label="Memory"
        unitLabel="Memory unit"
        min={0}
        max={4 * 1024}
        value={value}
        onValueChange={setValue}
      />
      <output>{String(value)}</output>
    </>
  );
}

test("changing units preserves MiB; typing and arrows use the displayed unit", async () => {
  // Radix scrolls the selected option into view, which jsdom doesn't implement.
  HTMLElement.prototype.scrollIntoView = vi.fn();
  render(<Example />);
  const input = screen.getByRole<HTMLInputElement>("spinbutton", {
    name: "Memory",
  });
  const units = screen.getByRole("combobox", { name: "Memory unit" });
  fireEvent.keyDown(units, { key: "Enter" });
  const gib = await screen.findByRole("option", { name: "GiB" });
  expect(screen.queryByRole("option", { name: "TiB" })).toBeNull();
  fireEvent.click(gib);
  expect(input.valueAsNumber).toBe(0.5);
  expect(screen.getByRole("status").textContent).toBe("512");
  fireEvent.change(input, { target: { value: "2" } });
  expect(screen.getByRole("status").textContent).toBe("2048");
  fireEvent.click(screen.getByRole("button", { name: "Increase value" }));
  expect(input.valueAsNumber).toBe(3);
  expect(screen.getByRole("status").textContent).toBe("3072");
  for (const invalid of ["", "5", "0.0001"]) {
    fireEvent.change(input, { target: { value: invalid } });
    expect(input.checkValidity()).toBe(false);
  }
  fireEvent.change(input, { target: { value: "0" } });
  expect(input.checkValidity()).toBe(true);
  expect(screen.getByRole("status").textContent).toBe("0");
});

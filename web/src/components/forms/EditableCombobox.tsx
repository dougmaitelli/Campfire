import { useId, useRef, useState, type ComponentProps } from "react";
import { ChevronDown } from "lucide-react";
import { TextInput } from "./TextInput";
import "./select.css";
import "./editable-combobox.css";

type Props = Pick<
  ComponentProps<"input">,
  "id" | "required" | "placeholder" | "aria-describedby" | "aria-invalid"
> & {
  value: string;
  options: { value: string; label: string }[];
  menuLabel: string;
  emptyLabel: string;
  onValueChange: (value: string) => void;
};

// The text is the value, not a search box that must resolve to a listed item.
export function EditableCombobox({
  value,
  options,
  menuLabel,
  emptyLabel,
  onValueChange,
  ...props
}: Props) {
  const id = useId();
  const anchor = `--combo-${id.replace(/[^a-zA-Z0-9_-]/g, "")}`;
  const input = useRef<HTMLInputElement>(null);
  const popup = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);
  const [filter, setFilter] = useState("");
  const [active, setActive] = useState(-1);
  const visible = options.filter((item) =>
    `${item.value} ${item.label}`
      .toLowerCase()
      .includes(filter.trim().toLowerCase()),
  );
  function show(query = "") {
    setFilter(query);
    setActive(-1);
    popup.current?.showPopover();
    setOpen(true);
  }
  function close() {
    popup.current?.hidePopover();
    setOpen(false);
    setActive(-1);
  }
  function choose(next: string) {
    onValueChange(next);
    close();
  }
  return (
    <div className="editable-combo" style={{ anchorName: anchor }}>
      <TextInput
        {...props}
        ref={input}
        role="combobox"
        autoComplete="off"
        spellCheck={false}
        value={value}
        aria-autocomplete="list"
        aria-expanded={open}
        aria-controls={id}
        aria-activedescendant={
          open && active >= 0 ? `${id}-${active}` : undefined
        }
        onClick={() => show()}
        onBlur={close}
        onChange={(event) => {
          onValueChange(event.target.value);
          show(event.target.value);
        }}
        onKeyDown={(event) => {
          if (event.key === "Escape" && open) {
            event.preventDefault();
            event.stopPropagation();
            close();
          }
          if (event.key === "Enter" && open) {
            event.preventDefault();
            const next = visible[active];
            if (next) choose(next.value);
            else close();
          }
          if (event.key === "ArrowDown" || event.key === "ArrowUp") {
            event.preventDefault();
            if (!open) show();
            const count = open ? visible.length : options.length;
            if (!count) return;
            const next =
              active < 0
                ? event.key === "ArrowDown"
                  ? 0
                  : count - 1
                : (active + (event.key === "ArrowDown" ? 1 : -1) + count) %
                  count;
            setActive(next);
            requestAnimationFrame(() =>
              document
                .getElementById(`${id}-${next}`)
                ?.scrollIntoView({ block: "nearest" }),
            );
          }
        }}
      />
      <button
        className="editable-combo-toggle"
        type="button"
        tabIndex={-1}
        aria-label={menuLabel}
        aria-controls={id}
        aria-expanded={open}
        onMouseDown={(event) => event.preventDefault()}
        onClick={() => {
          input.current?.focus();
          if (open && !filter) close();
          else show();
        }}
      >
        <ChevronDown size={16} aria-hidden="true" />
      </button>
      <div
        popover="manual"
        ref={popup}
        id={id}
        role="listbox"
        aria-label={menuLabel}
        className="select-menu editable-combo-menu"
        style={{ positionAnchor: anchor }}
      >
        {visible.map((item, i) => (
          <div
            key={`${item.value}-${i}`}
            role="option"
            id={`${id}-${i}`}
            aria-selected={item.value === value}
            className="select-option"
            data-highlighted={active === i ? "" : undefined}
            data-state={item.value === value ? "checked" : undefined}
            onMouseDown={(event) => event.preventDefault()}
            onMouseMove={() => setActive(i)}
            onClick={() => choose(item.value)}
          >
            {item.value}
            {item.label && ` · ${item.label}`}
          </div>
        ))}
        {!visible.length && (
          <div
            role="option"
            aria-selected={false}
            aria-disabled="true"
            className="select-option"
            data-disabled=""
          >
            {emptyLabel}
          </div>
        )}
      </div>
    </div>
  );
}

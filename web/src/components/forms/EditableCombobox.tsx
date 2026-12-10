import { useId, useRef, useState, type ComponentProps } from "react";
import { ChevronDown, Trash2 } from "lucide-react";
import { TextInput } from "./TextInput";
import "./popup-surface.css";
import "./select.css";
import "./editable-combobox.css";

type Props = Pick<
  ComponentProps<"input">,
  | "id"
  | "required"
  | "placeholder"
  | "aria-describedby"
  | "aria-invalid"
  | "aria-label"
  | "readOnly"
  | "maxLength"
  | "autoCapitalize"
> & {
  value: string;
  options: {
    value: string;
    label: string;
    id?: number;
    remove?: { label: string; run: () => void };
  }[];
  selectedID?: number | null;
  onOpen?: () => void;
  // Use the enclosing control's anchor when it also contains a prefix or border.
  menuAnchor?: string;
  menuLabel: string;
  emptyLabel: string;
  onValueChange: (value: string, id?: number) => void;
  // In a command input, unhighlighted Enter submits and closed arrows recall history.
  onRecall?: (direction: number) => void;
  footerActions?: { label: string; disabled?: boolean; run: () => void }[];
};

// The text is the value, not a search box that must resolve to a listed item.
export function EditableCombobox({
  value,
  options,
  selectedID,
  onOpen,
  menuLabel,
  menuAnchor,
  emptyLabel,
  onValueChange,
  onRecall,
  footerActions = [],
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
    if (props.readOnly) return;
    if (!open) onOpen?.();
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
  function activate(index: number) {
    const option = visible[index];
    if (option) return choose(option);
    const action = footerActions[index - visible.length];
    if (action?.disabled) return;
    close();
    action?.run();
  }
  function isSelected(option: Props["options"][number]) {
    return option.id === undefined
      ? option.value === value
      : option.id === selectedID;
  }
  function choose(option: Props["options"][number]) {
    onValueChange(option.value, option.id);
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
        onClick={() => {
          if (!onRecall) show();
        }}
        onBlur={close}
        onChange={(event) => {
          onValueChange(event.target.value);
          const query = event.target.value;
          if (onRecall && !query.trim()) close();
          else show(query);
        }}
        onKeyDown={(event) => {
          if (props.readOnly || event.nativeEvent.isComposing) return;
          if (
            onRecall &&
            !open &&
            (event.key === "ArrowUp" || event.key === "ArrowDown")
          ) {
            event.preventDefault();
            onRecall(event.key === "ArrowUp" ? -1 : 1);
            return;
          }
          const removal = open && visible[active]?.remove;
          if (removal && event.shiftKey && event.key === "Delete") {
            event.preventDefault();
            close();
            removal.run();
            return;
          }
          if (event.key === "Escape" && open) {
            event.preventDefault();
            event.stopPropagation();
            close();
          }
          if (
            open &&
            (event.key === "Enter" ||
              (onRecall &&
                event.key === "Tab" &&
                !event.shiftKey &&
                active >= 0))
          ) {
            if (onRecall && active < 0) {
              close();
              return;
            }
            event.preventDefault();
            activate(active);
          }
          if (event.key === "ArrowDown" || event.key === "ArrowUp") {
            event.preventDefault();
            if (!open) show();
            const count =
              (open ? visible.length : options.length) + footerActions.length;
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
        disabled={props.readOnly}
        tabIndex={onRecall ? 0 : -1}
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
        className="popup-surface editable-combo-menu"
        style={{ positionAnchor: menuAnchor ?? anchor }}
      >
        {visible.map((item, i) => {
          const option = (
            <div
              key={item.id ?? `${item.value}-${i}`}
              role="option"
              id={`${id}-${i}`}
              aria-selected={isSelected(item)}
              aria-keyshortcuts={item.remove ? "Shift+Delete" : undefined}
              className="select-option"
              data-highlighted={active === i ? "" : undefined}
              data-state={isSelected(item) ? "checked" : undefined}
              onMouseDown={(event) => event.preventDefault()}
              onMouseMove={() => {
                if (!onRecall) setActive(i);
              }}
              onClick={() => choose(item)}
            >
              {item.value}
              {item.label && ` · ${item.label}`}
            </div>
          );
          if (!item.remove) return option;
          const remove = item.remove;
          return (
            <div
              className="editable-combo-row"
              role="presentation"
              key={item.id ?? i}
            >
              {option}
              <button
                className="editable-combo-remove"
                type="button"
                tabIndex={-1}
                aria-label={remove.label}
                title={`${remove.label} (Shift+Delete)`}
                onMouseDown={(event) => event.preventDefault()}
                onClick={() => {
                  close();
                  remove.run();
                }}
              >
                <Trash2 size={16} aria-hidden="true" />
              </button>
            </div>
          );
        })}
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
        {footerActions.length > 0 && (
          <div role="presentation" className="editable-combo-footer">
            {footerActions.map((action, i) => {
              const index = visible.length + i;
              return (
                <div
                  key={action.label}
                  role="option"
                  aria-selected={false}
                  aria-disabled={!!action.disabled}
                  id={`${id}-${index}`}
                  className="select-option"
                  data-highlighted={active === index ? "" : undefined}
                  data-disabled={action.disabled ? "" : undefined}
                  onMouseDown={(event) => event.preventDefault()}
                  onClick={() => activate(index)}
                >
                  {action.label}
                </div>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}

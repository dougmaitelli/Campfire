import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Check, ChevronLeft, ChevronRight } from "lucide-react";
import { PAGE_SIZES, type PaginationMetadata } from "../../api/pagination";
import { Button } from "../forms/Button";
import { TextInput } from "../forms/TextInput";
import { Select } from "../forms/Select";
import "./pagination.css";

// Let flexbox decide what fits, including translated labels and digit widths.
// Changing justification only moves the groups; it cannot change the wrap.
function alignPagination(nav: HTMLElement | null) {
  if (!nav || typeof ResizeObserver === "undefined") return;
  const pages = nav.firstElementChild!;
  const meta = nav.lastElementChild!;
  const observer = new ResizeObserver(() => {
    nav.toggleAttribute(
      "data-wrapped",
      meta.getBoundingClientRect().top >= pages.getBoundingClientRect().bottom,
    );
  });
  observer.observe(nav);
  return () => observer.disconnect();
}

function PageInput({
  page,
  total,
  disabled,
  onPageChange,
}: {
  page: number;
  total: number;
  disabled: boolean;
  onPageChange: (page: number) => void;
}) {
  const { t } = useTranslation();
  const field = useRef<HTMLInputElement>(null);
  const [editing, setEditing] = useState(false);

  function reset() {
    const input = field.current!;
    input.setCustomValidity("");
    input.value = String(page);
    setEditing(false);
  }

  function submit() {
    const input = field.current!;
    const next = Number(input.value);
    if (!/^[0-9]+$/.test(input.value) || next < 1 || next > total) {
      input.setCustomValidity(t("pagination.pageRange", { total }));
      input.reportValidity();
      input.select();
      return;
    }
    if (document.activeElement === input) input.blur();
    else reset();
    if (next !== page) onPageChange(next);
  }

  return (
    <span
      className="pagination-jump"
      onBlur={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget)) reset();
      }}
      onKeyDown={(event) => {
        if (event.nativeEvent.isComposing) return;
        if (event.key === "Escape" && event.target instanceof HTMLElement) {
          event.preventDefault();
          event.stopPropagation();
          event.target.blur();
        }
      }}
    >
      <TextInput
        ref={field}
        aria-current="page"
        aria-label={t("pagination.goTo")}
        inputMode="numeric"
        enterKeyHint="go"
        autoComplete="off"
        style={{
          width: `calc(${String(Math.max(page, total)).length}ch + 1.75rem)`,
        }}
        defaultValue={page}
        disabled={disabled}
        onFocus={(event) => event.currentTarget.select()}
        onChange={({ currentTarget }) => {
          currentTarget.setCustomValidity("");
          setEditing(currentTarget.value !== String(page));
        }}
        onKeyDown={(event) => {
          if (event.key !== "Enter" || event.nativeEvent.isComposing) return;
          event.preventDefault();
          submit();
        }}
      />
      {editing && (
        <Button
          type="button"
          iconOnly
          variant="primary"
          aria-label={t("pagination.confirmPage")}
          disabled={disabled}
          onMouseDown={(event) => event.preventDefault()}
          onClick={submit}
        >
          <Check aria-hidden="true" />
        </Button>
      )}
    </span>
  );
}

export function Pagination({
  pagination,
  onPageChange,
  onPageSizeChange,
  loading = false,
  label,
}: {
  pagination: PaginationMetadata | undefined;
  onPageChange: (page: number) => void;
  onPageSizeChange: (size: number) => void;
  loading?: boolean;
  label?: string;
}) {
  const { t } = useTranslation();
  if (!pagination) return null;
  const {
    page,
    page_size: size,
    total_pages: total,
    total_items: count,
  } = pagination;
  if (!count && page === 1) return null;
  const offset = (page - 1) * size;
  const start = offset < count ? offset + 1 : 0;
  const end = offset < count ? Math.min(offset + size, count) : 0;
  // A stale URL must still offer a way back after the list shrinks.
  const last = Math.max(1, total);
  const numbers =
    last === 1 && page === 1
      ? null
      : [...new Set([1, last, page - 1, page, page + 1])]
          .filter((n) => n === page || (n >= 1 && n <= last))
          .sort((a, b) => a - b);
  return (
    <div
      role={numbers ? "navigation" : "group"}
      ref={numbers ? alignPagination : undefined}
      className={`pagination page-inset${Math.max(page, total) > 3 ? " pagination-long" : ""}`}
      aria-label={label ?? t("pagination.label")}
      aria-busy={loading}
    >
      {numbers && (
        <div className="pagination-pages">
          <Button
            iconOnly
            aria-label={t("pagination.previous")}
            disabled={loading || page <= 1}
            onClick={() => onPageChange(Math.min(page - 1, last))}
          >
            <ChevronLeft aria-hidden="true" />
          </Button>
          {numbers.map((n, index) => (
            <span className="pagination-page" key={n}>
              {index > 0 && n > numbers[index - 1]! + 1 && (
                <span aria-hidden="true">…</span>
              )}
              {n === page ? (
                <PageInput
                  key={size}
                  page={page}
                  total={last}
                  disabled={loading}
                  onPageChange={onPageChange}
                />
              ) : (
                <Button
                  aria-label={t("pagination.page", { page: n })}
                  disabled={loading}
                  onClick={() => onPageChange(n)}
                >
                  {n}
                </Button>
              )}
            </span>
          ))}
          <Button
            iconOnly
            aria-label={t("pagination.next")}
            disabled={loading || page >= total}
            onClick={() => onPageChange(page + 1)}
          >
            <ChevronRight aria-hidden="true" />
          </Button>
        </div>
      )}
      <div className="pagination-meta">
        <label>
          {t("pagination.show")}
          <Select
            aria-label={t("pagination.pageSize")}
            value={size}
            disabled={loading}
            onValueChange={(value) => onPageSizeChange(Number(value))}
          >
            {[...new Set([...PAGE_SIZES, size])]
              .sort((a, b) => a - b)
              .map((value) => (
                <option key={value} value={value}>
                  {value}
                </option>
              ))}
          </Select>
        </label>
        <span className="pagination-summary" role="status">
          {t("pagination.summary", { start, end, count })}
        </span>
      </div>
    </div>
  );
}

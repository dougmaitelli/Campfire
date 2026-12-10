import { apiFetch, readJSON } from "./client";
import i18n from "../i18n";

export const PAGE_SIZE = 20;
export const PAGE_SIZES = [20, 50, 100];
export interface PaginationMetadata {
  page: number;
  page_size: number;
  total_items: number;
  total_pages: number;
}
export interface Page<T> {
  items: T[];
  pagination: PaginationMetadata;
}
export function validPageBounds<T>(
  value: Partial<Page<T>> | null,
): value is Page<T> {
  if (!Array.isArray(value?.items) || !value.pagination) return false;
  const p = value.pagination;
  return (
    [p.page, p.page_size, p.total_items, p.total_pages].every(
      (n) => Number.isSafeInteger(n) && n >= 0,
    ) &&
    p.page >= 1 &&
    p.page_size >= 1 &&
    p.page_size <= 100 &&
    p.total_pages === Math.ceil(p.total_items / p.page_size) &&
    value.items.length <= p.page_size
  );
}
export async function readPage<T>(
  url: string,
  signal: AbortSignal,
): Promise<Page<T>> {
  const value = await readJSON<Partial<Page<T>> | null>(
    await apiFetch(url, { signal }),
  );
  if (!validPageBounds(value))
    throw new Error(i18n.t("pagination.unexpectedResponse"));
  return value;
}
export function pageQuery(page = 1, size = PAGE_SIZE): URLSearchParams {
  return new URLSearchParams({
    page: String(page),
    page_size: String(size),
  });
}

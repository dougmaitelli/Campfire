import { useCallback } from "react";
import { PAGE_SIZE, readPageQuery } from "../api/pagination";
import { useCurrentRoute } from "../routing/useCurrentPage";

// Keep page/filter state in the hash router so Back/Forward restores a page.
// Nested lists use their own parameter rather than changing their parent's page.
export function usePagination(parameter = "page") {
  const route = useCurrentRoute();
  const query = new URLSearchParams(route.split("?")[1] ?? "");
  const { page = 1, page_size: pageSize = PAGE_SIZE } = readPageQuery(
    query,
    parameter,
  );
  const sizeParameter = `${parameter}_size`;
  const update = useCallback((changes: Record<string, string | null>) => {
    const current = window.location.hash.slice(1);
    const [path, search] = current.split("?");
    const next = new URLSearchParams(search);
    for (const [key, value] of Object.entries(changes)) {
      if (value === null || value === "") next.delete(key);
      else next.set(key, value);
    }
    window.location.hash = `${path}${next.size ? `?${next}` : ""}`;
  }, []);
  const setPage = useCallback(
    (next: number) => update({ [parameter]: next === 1 ? null : String(next) }),
    [parameter, update],
  );
  const setPageSize = useCallback(
    (size: number) =>
      update({
        [parameter]: null,
        [sizeParameter]: size === PAGE_SIZE ? null : String(size),
      }),
    [parameter, sizeParameter, update],
  );
  return { page, pageSize, setPage, setPageSize, query, update };
}

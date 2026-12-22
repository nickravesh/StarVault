// The library's columns (spec §2): four that are always there, and three
// the header's menu adds.
import { Sort } from "$bindings/starvault/core/index/models";

export type Column = { id: string; label: string; width: string; sort?: Sort; optional?: boolean };

export const COLUMNS: Column[] = [
  { id: "name", label: "Name", width: "minmax(140px, 1fr)", sort: Sort.SortName },
  { id: "status", label: "Status", width: "150px", sort: Sort.SortStatus },
  { id: "updated", label: "Updated", width: "120px", sort: Sort.SortUpdated },
  { id: "language", label: "Language", width: "100px", optional: true },
  { id: "starred", label: "Starred", width: "100px", sort: Sort.SortStarred, optional: true },
  { id: "from", label: "From", width: "130px", optional: true },
  { id: "size", label: "Size", width: "90px", sort: Sort.SortSize },
];

const KEY = "starvault.columns";

/** loadColumns returns the optional columns the user chose to show. */
export function loadColumns(): string[] {
  try {
    const ids: unknown = JSON.parse(localStorage.getItem(KEY) ?? "[]");
    return Array.isArray(ids) ? COLUMNS.filter((c) => c.optional && ids.includes(c.id)).map((c) => c.id) : [];
  } catch {
    return [];
  }
}

export function saveColumns(ids: string[]) {
  localStorage.setItem(KEY, JSON.stringify(ids));
}

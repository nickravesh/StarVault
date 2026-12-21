<script lang="ts">
  // The library list: virtual, so 10,000 repos scroll as smoothly as 10.
  // Rows are fetched from the local index in blocks by offset, which lets
  // the scrollbar jump anywhere; a new revision re-fetches what's visible.
  import { SvelteMap } from "svelte/reactivity";
  import { VS } from "./api";
  import { STATUS } from "./status";
  import { bytes, exact, relTime, splitName } from "./format";
  import { clock } from "./clock.svelte";
  import { History, Hold, Status } from "$bindings/starvault/core/domain/models";
  import { Sort, type RepoRow } from "$bindings/starvault/core/index/models";
  import type { Progress } from "$bindings/starvault/core/vault/models";

  type Props = {
    query: string;
    sort: Sort;
    revision: number;
    selectedId: number | null;
    progress: SvelteMap<number, Progress>;
    onselect: (id: number) => void;
    onopen: () => void;
    onsort: (s: Sort) => void;
    /** onpage reports each block as it loads: the total and notes (the same
     * for every block of a query) and the index revision the rows reflect. */
    onpage: (total: number, notes: string[], revision: number) => void;
  };
  let { query, sort, revision, selectedId, progress, onselect, onopen, onsort, onpage }: Props = $props();

  const ROW = 28;
  const BLOCK = 100;
  const OVERSCAN = 8;

  let viewport = $state<HTMLDivElement | null>(null);
  let scrollTop = $state(0);
  let height = $state(0);
  let total = $state(0);
  const blocks = new SvelteMap<number, RepoRow[]>();
  // The revision each block was read at, so an older answer that arrives
  // late never replaces newer rows.
  const blockRevision = new Map<number, number>();
  const inflight = new Set<number>();
  let generation = 0;
  let loadedRevision = -1;

  let first = $derived(Math.max(0, Math.floor(scrollTop / ROW) - OVERSCAN));
  let last = $derived(Math.min(total, Math.ceil((scrollTop + height) / ROW) + OVERSCAN));
  let indexes = $derived(Array.from({ length: Math.max(0, last - first) }, (_, i) => first + i));

  async function load(block: number, gen: number) {
    if (inflight.has(block)) return;
    inflight.add(block);
    try {
      const page = await VS.ListRepos({ query, sort, offset: block * BLOCK, limit: BLOCK });
      if (gen !== generation || (blockRevision.get(block) ?? -1) > page.revision) return;
      blockRevision.set(block, page.revision);
      total = page.total;
      blocks.set(block, page.rows ?? []);
      onpage(page.total, page.notes ?? [], page.revision);
    } catch {
      // Leave the block empty; the next change or scroll tries again.
    } finally {
      inflight.delete(block);
    }
  }

  // A new query or sort starts over at the top.
  $effect(() => {
    void query;
    void sort;
    generation++;
    blocks.clear();
    blockRevision.clear();
    inflight.clear();
    loadedRevision = -1;
    total = 0;
    if (viewport) viewport.scrollTop = 0;
    scrollTop = 0;
    load(0, generation);
  });

  // A new revision refreshes the visible blocks and forgets the rest.
  $effect(() => {
    const rev = revision;
    if (rev === loadedRevision) return;
    loadedRevision = rev;
    const gen = generation;
    const keep = new Set(visibleBlocks());
    for (const b of [...blocks.keys()]) {
      if (!keep.has(b)) {
        blocks.delete(b);
        blockRevision.delete(b);
      }
    }
    inflight.clear();
    for (const b of keep) load(b, gen);
  });

  // Scrolling fetches blocks that aren't loaded yet.
  $effect(() => {
    const gen = generation;
    for (let b = Math.floor(first / BLOCK); b <= Math.floor(Math.max(first, last - 1) / BLOCK); b++) {
      if (!blocks.has(b) && b * BLOCK < Math.max(total, 1)) load(b, gen);
    }
  });

  function visibleBlocks(): number[] {
    const out: number[] = [];
    for (let b = Math.floor(first / BLOCK); b <= Math.floor(Math.max(first, last - 1) / BLOCK); b++) out.push(b);
    return out;
  }

  function rowAt(i: number): RepoRow | undefined {
    return blocks.get(Math.floor(i / BLOCK))?.[i % BLOCK];
  }

  function indexOf(id: number | null): number {
    if (id === null) return -1;
    for (const [b, rows] of blocks) {
      const j = rows.findIndex((r) => r.id === id);
      if (j >= 0) return b * BLOCK + j;
    }
    return -1;
  }

  /** scrollToIndex brings a row into view. */
  export function scrollToIndex(i: number) {
    if (!viewport) return;
    const top = i * ROW;
    if (top < viewport.scrollTop) viewport.scrollTop = top;
    else if (top + ROW > viewport.scrollTop + viewport.clientHeight) viewport.scrollTop = top + ROW - viewport.clientHeight;
  }

  /** moveTo selects the row at index i, loading it if needed. */
  export async function moveTo(i: number) {
    if (total === 0) return;
    const idx = Math.max(0, Math.min(total - 1, i));
    const b = Math.floor(idx / BLOCK);
    if (!blocks.has(b)) await load(b, generation);
    const row = rowAt(idx);
    if (row) {
      onselect(row.id);
      scrollToIndex(idx);
    }
  }

  /** move moves the selection by delta rows (arrow keys, page keys). */
  export function move(delta: number) {
    const cur = indexOf(selectedId);
    return moveTo(cur < 0 ? Math.ceil(scrollTop / ROW) : cur + delta);
  }

  /** neighbour is the loaded row after id, or before it if id is last, to
   * keep a selection when id leaves the list (Remove). */
  export function neighbour(id: number): number | null {
    const i = indexOf(id);
    if (i < 0) return null;
    for (const j of [i + 1, i - 1]) {
      const r = j >= 0 && j < total ? rowAt(j) : undefined;
      if (r && r.id !== id) return r.id;
    }
    return null;
  }

  /** pageRows is how many rows fit in the viewport. */
  export function pageRows(): number {
    return Math.max(1, Math.floor(height / ROW) - 1);
  }

  /** firstLoaded finds the first loaded row matching pred, for the "Try it" hint. */
  export function firstLoaded(pred: (r: RepoRow) => boolean): { id: number; index: number } | null {
    const visible = visibleBlocks();
    for (const b of visible) {
      const rows = blocks.get(b) ?? [];
      const j = rows.findIndex(pred);
      if (j >= 0) return { id: rows[j].id, index: b * BLOCK + j };
    }
    return null;
  }

  /** focus puts keyboard focus on the list. */
  export function focus() {
    viewport?.focus();
  }

  function rowId(e: MouseEvent): number | null {
    const el = (e.target as HTMLElement | null)?.closest<HTMLElement>("[data-id]");
    return el ? Number(el.dataset.id) : null;
  }

  function sizeText(r: RepoRow): string {
    if (r.sizeBytes <= 0) return "—";
    return (r.sizeIsEstimate ? "≈ " : "") + bytes(r.sizeBytes);
  }

  const columns: { label: string; sort: Sort }[] = [
    { label: "Name", sort: Sort.SortName },
    { label: "Status", sort: Sort.SortStatus },
    { label: "Updated", sort: Sort.SortUpdated },
    { label: "Size", sort: Sort.SortSize },
  ];
</script>

<div class="flex h-full min-h-0 flex-col">
  <div class="cols text-muted-foreground border-b text-[11px]">
    {#each columns as c (c.sort)}
      <button
        type="button"
        class="hover:text-foreground truncate px-3 py-1.5 text-left font-medium {sort === c.sort ? 'text-foreground' : ''}"
        aria-pressed={sort === c.sort}
        title={sort === c.sort ? "Back to newest stars first" : `Sort by ${c.label.toLowerCase()}`}
        onclick={() => onsort(sort === c.sort ? Sort.SortStarred : c.sort)}
      >
        {c.label}{sort === c.sort ? " ↓" : ""}
      </button>
    {/each}
  </div>
  <div
    bind:this={viewport}
    bind:clientHeight={height}
    onscroll={() => (scrollTop = viewport?.scrollTop ?? 0)}
    onkeydown={(e) => {
      // Arrows, Return and type-to-find are handled for the whole window
      // (Library). Space is kept for the README preview (spec §3.2), so it
      // must not scroll the list.
      if (e.key === " ") e.preventDefault();
    }}
    onclick={(e) => {
      const id = rowId(e);
      if (id !== null) onselect(id);
    }}
    ondblclick={(e) => {
      const id = rowId(e);
      if (id !== null) {
        onselect(id);
        onopen();
      }
    }}
    class="relative min-h-0 flex-1 overflow-y-auto outline-none"
    role="listbox"
    tabindex="0"
    aria-label="Repos"
    aria-activedescendant={selectedId !== null && indexOf(selectedId) >= 0 ? `repo-${selectedId}` : undefined}
  >
    <div style="height: {total * ROW}px" class="relative">
      {#each indexes as i (i)}
        {@const r = rowAt(i)}
        {#if r}
          {@const st = STATUS[r.status]}
          {@const n = splitName(r.fullName)}
          {@const p = r.status === Status.StatusUpdating ? progress.get(r.id) : undefined}
          <div
            id="repo-{r.id}"
            role="option"
            data-id={r.id}
            aria-selected={r.id === selectedId}
            aria-label="{r.fullName}, {st?.word ?? r.status}{r.updatedAt ? `, updated ${relTime(r.updatedAt, clock.now)}` : ''}"
            class="cols row absolute right-0 left-0 border-b {r.id === selectedId ? 'bg-selection' : ''}"
            style="top: {i * ROW}px; height: {ROW}px"
          >
            <div class="relative min-w-0 truncate px-3">
              <span class="text-muted-foreground">{n.owner}/</span>{n.name}
              {#if r.history === History.HistoryCurrent && r.hold === Hold.HoldNone}
                <span class="text-muted-foreground"> · current version only</span>
              {/if}
              {#if p}
                <div
                  class="bg-border absolute right-3 bottom-[3px] left-3 h-[2px] overflow-hidden rounded"
                  role="progressbar"
                  aria-label="Download progress"
                  aria-valuemin={0}
                  aria-valuemax={100}
                  aria-valuenow={Math.round(p.percent)}
                >
                  <div class="bg-updating h-full transition-[width] duration-300" style="width: {p.percent}%"></div>
                </div>
              {/if}
            </div>
            <div class="truncate px-3 font-medium {st?.cls ?? ''}">
              <span aria-hidden="true">{st?.glyph}</span>
              {st?.word ?? r.status}
            </div>
            <div class="truncate px-3" title={exact(r.updatedAt)}>{relTime(r.updatedAt, clock.now)}</div>
            <div class="truncate px-3 text-right">{sizeText(r)}</div>
          </div>
        {:else}
          <div class="cols absolute right-0 left-0 border-b" style="top: {i * ROW}px; height: {ROW}px" aria-hidden="true">
            <div class="px-3"><div class="bg-muted mt-[9px] h-2.5 w-40 rounded"></div></div>
          </div>
        {/if}
      {/each}
    </div>
  </div>
</div>

<style>
  .cols {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 150px 120px 90px;
    align-items: center;
  }
  .row {
    cursor: default;
  }
</style>

<script lang="ts">
  // The library list: virtual, so 10,000 repos scroll as smoothly as 10.
  // Rows are fetched from the local index in blocks by offset, which lets
  // the scrollbar jump anywhere; a new revision re-fetches what's visible.
  import { SvelteMap } from "svelte/reactivity";
  import { VS } from "./api";
  import MenuButton from "./MenuButton.svelte";
  import { COLUMNS } from "./columns";
  import { STATUS, sourceNames } from "./status";
  import { bytes, date, exact, relTime, splitName } from "./format";
  import { isAdding } from "./platform";
  import { clock } from "./clock.svelte";
  import { History, Hold, Status } from "$bindings/starvault/core/domain/models";
  import { Sort, type RepoRow } from "$bindings/starvault/core/index/models";
  import type { Progress } from "$bindings/starvault/core/vault/models";

  /** How a row joins the selection: alone, added or taken out (⌘-click), or
   * with everything from the last one to it (⇧-click). */
  export type Pick = "one" | "toggle" | "range";

  type Props = {
    query: string;
    sort: Sort;
    revision: number;
    /** the row the keyboard moves from */
    selectedId: number | null;
    /** every selected repo */
    chosen: ReadonlySet<number>;
    /** the optional columns shown */
    columns: string[];
    progress: SvelteMap<number, Progress>;
    onselect: (id: number, how: Pick) => void;
    oncolumns: (ids: string[]) => void;
    onopen: () => void;
    onsort: (s: Sort) => void;
    /** onpage reports each block as it loads: the total and notes (the same
     * for every block of a query) and the index revision the rows reflect. */
    onpage: (total: number, notes: string[], revision: number) => void;
  };
  let { query, sort, revision, selectedId, chosen, columns, progress, onselect, oncolumns, onopen, onsort, onpage }: Props = $props();

  const ROW = 28;
  const NAME_WIDTH = 140; // at least, as in columns.ts
  const BLOCK = 100;
  const OVERSCAN = 8;

  let shown = $derived(COLUMNS.filter((c) => !c.optional || columns.includes(c.id)));
  let extra = $derived(shown.filter((c) => c.optional));
  let grid = $derived(shown.map((c) => c.width).join(" "));
  // Below this the list scrolls sideways rather than hiding names.
  let minWidth = $derived(shown.reduce((w, c) => w + (parseInt(c.width) || NAME_WIDTH), 0));
  let columnMenu = $state<MenuButton | null>(null);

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

  /** ids returns everything the list shows, in order. It's kept until the
   * list changes, so holding ⇧↓ asks once. */
  export function ids(): Promise<number[]> {
    const key = `${revision}\n${sort}\n${query}`;
    if (allIds?.key !== key) {
      const got = VS.ListIDs(query, sort).then((l) => l ?? []);
      allIds = { key, got };
      got.catch(() => (allIds = null));
    }
    return allIds!.got;
  }
  let allIds: { key: string; got: Promise<number[]> } | null = null;

  /** moveTo selects the row at index i, loading it if needed, or with
   * extend, everything up to it. */
  export async function moveTo(i: number, extend = false) {
    if (total === 0) return;
    const idx = Math.max(0, Math.min(total - 1, i));
    const b = Math.floor(idx / BLOCK);
    if (!blocks.has(b)) await load(b, generation);
    const row = rowAt(idx);
    if (row) {
      onselect(row.id, extend ? "range" : "one");
      scrollToIndex(idx);
    }
  }

  /** move moves the selection by delta rows (arrow keys, page keys). */
  export function move(delta: number, extend = false) {
    const cur = indexOf(selectedId);
    return moveTo(cur < 0 ? Math.ceil(scrollTop / ROW) : cur + delta, extend);
  }

  /** neighbour is the nearest loaded row after id that isn't leaving the
   * list, or else before it, to keep a selection after Remove. */
  export function neighbour(id: number, leaving: ReadonlySet<number>): number | null {
    const at = indexOf(id);
    if (at < 0) return null;
    for (const step of [1, -1]) {
      for (let j = at + step; j >= 0 && j < total; j += step) {
        const r = rowAt(j);
        if (!r) break; // not loaded
        if (!leaving.has(r.id)) return r.id;
      }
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

  // contextMenu names the native menu for a row (contextMenus in menu.go).
  function contextMenu(r: RepoRow): string {
    if (chosen.size > 1 && chosen.has(r.id)) return "repos";
    if (r.updatedAt) return "repo";
    return r.status === Status.StatusNeedsOK && r.hold !== Hold.HoldDisk ? "repo-waiting" : "repo-new";
  }

  function sortTitle(label: string, s: Sort): string {
    if (s === Sort.SortStarred) return "Newest stars first";
    return sort === s ? "Back to newest stars first" : `Sort by ${label.toLowerCase()}`;
  }
</script>

<div class="relative h-full">
<!-- Outside the part that scrolls sideways, which would cut the menu off. -->
<div class="text-muted-foreground bg-background absolute top-0 right-0 z-10 text-[11px]">
  <MenuButton
    bind:this={columnMenu}
    label="Columns"
    class="hover:text-foreground px-2 py-1.5"
    items={COLUMNS.filter((c) => c.optional).map((c) => ({
      label: c.label,
      checked: columns.includes(c.id),
      run: () => oncolumns(columns.includes(c.id) ? columns.filter((x) => x !== c.id) : [...columns, c.id]),
    }))}>⋯</MenuButton
  >
</div>
<div class="h-full overflow-x-auto overflow-y-hidden">
<div class="flex h-full min-h-0 flex-col" style="min-width: {minWidth}px; --grid: {grid}">
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    class="text-muted-foreground relative border-b text-[11px]"
    oncontextmenu={(e) => {
      e.preventDefault();
      e.stopPropagation();
      columnMenu?.show();
    }}
  >
    <div class="cols">
      {#each shown as c (c.id)}
        {#if c.sort}
          {@const s = c.sort}
          <button
            type="button"
            class="hover:text-foreground truncate px-3 py-1.5 text-left font-medium {sort === s ? 'text-foreground' : ''}"
            aria-pressed={sort === s}
            title={sortTitle(c.label, s)}
            onclick={() => onsort(sort === s ? Sort.SortStarred : s)}
          >
            {c.label}{sort === s ? " ↓" : ""}
          </button>
        {:else}
          <span class="truncate px-3 py-1.5 font-medium">{c.label}</span>
        {/if}
      {/each}
    </div>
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
    onmousedown={(e) => {
      if (e.shiftKey) e.preventDefault(); // ⇧-click selects rows, not text
    }}
    onclick={(e) => {
      const id = rowId(e);
      if (id === null) return;
      viewport?.focus();
      onselect(id, e.shiftKey ? "range" : isAdding(e) ? "toggle" : "one");
    }}
    ondblclick={(e) => {
      const id = rowId(e);
      if (id !== null && !e.shiftKey && !isAdding(e)) {
        onselect(id, "one");
        onopen();
      }
    }}
    oncontextmenu={(e) => {
      const id = rowId(e);
      // A right-click acts on the selection it's on, or on its own row.
      if (id !== null && !chosen.has(id)) onselect(id, "one");
      if (id === null && e.target === viewport && selectedId !== null) {
        // The keyboard's menu key: open it at the selected row.
        const row = document.getElementById(`repo-${selectedId}`);
        if (!row) return;
        e.preventDefault();
        e.stopPropagation();
        const at = row.getBoundingClientRect();
        row.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: at.left + 24, clientY: at.bottom }));
      }
    }}
    class="relative min-h-0 flex-1 overflow-y-auto outline-none"
    role="listbox"
    tabindex="0"
    aria-label="Repos"
    aria-multiselectable="true"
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
            aria-selected={chosen.has(r.id)}
            aria-label="{r.fullName}, {st?.word ?? r.status}{r.updatedAt ? `, updated ${relTime(r.updatedAt, clock.now)}` : ''}"
            class="cols row absolute right-0 left-0 border-b {chosen.has(r.id) ? 'bg-selection' : ''}"
            style="top: {i * ROW}px; height: {ROW}px; --custom-contextmenu: {contextMenu(r)}"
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
            {#each extra as c (c.id)}
              {#if c.id === "language"}
                <div class="truncate px-3">{r.language}</div>
              {:else if c.id === "starred"}
                <div class="truncate px-3" title={exact(r.starredAt)}>{r.starredAt ? date(r.starredAt, clock.now) : ""}</div>
              {:else if c.id === "from"}
                {@const from = sourceNames(r.sources ?? [])}
                <div class="truncate px-3" title={from}>{from}</div>
              {/if}
            {/each}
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
</div>
</div>

<style>
  .cols {
    display: grid;
    grid-template-columns: var(--grid);
    align-items: center;
  }
  .row {
    cursor: default;
  }
</style>

<script lang="ts">
  // Activity (spec §2, ⌘Y): what StarVault did and saw, newest first,
  // grouped by day. Each line links to its repo.
  import { onMount } from "svelte";
  import { Button } from "$lib/components/ui/button";
  import { VS, onChange } from "./api";
  import { groupByDay, line, type Line } from "./activity";
  import { exact } from "./format";
  import { clock } from "./clock.svelte";

  let { onrepo, onclose }: { onrepo: (id: number) => void; onclose: () => void } = $props();

  let lines = $state<Line[]>([]);
  let next = $state(0);
  let loaded = $state(false);
  let failed = $state(false);
  let loadingMore = false;
  let closeButton = $state<HTMLElement | null>(null);

  const timeFmt = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit" });
  let groups = $derived(groupByDay(lines, clock.now));

  async function loadFirst() {
    try {
      const page = await VS.Activity(0);
      const fresh = page.entries.map(line);
      // Keep older pages already loaded; drop lines the first page replaces
      // (a day's collapsed line changes in place).
      const ids = new Set(fresh.map((l) => l.id));
      const oldest = fresh.length ? fresh[fresh.length - 1].id : Infinity;
      lines = [...fresh, ...lines.filter((l) => !ids.has(l.id) && l.id < oldest)];
      if (!loaded) next = page.next;
      failed = false;
    } catch {
      failed = true;
    }
    loaded = true;
  }

  async function loadMore() {
    if (!next || loadingMore) return;
    loadingMore = true;
    try {
      const page = await VS.Activity(next);
      lines = [...lines, ...page.entries.map(line)];
      next = page.next;
    } finally {
      loadingMore = false;
    }
  }

  onMount(() => {
    loadFirst();
    closeButton?.focus();
    return onChange(() => loadFirst());
  });

  function onkeydown(e: KeyboardEvent) {
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      onclose();
    }
  }
</script>

<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<section class="flex h-full min-h-0 flex-col" aria-labelledby="activity-h" {onkeydown}>
  <header class="flex items-center gap-3 border-b px-4 py-2">
    <h2 id="activity-h" class="m-0 flex-1 text-[15px] font-semibold">Activity</h2>
    <Button bind:ref={closeButton} size="sm" variant="ghost" onclick={onclose} title="Esc">Back to library</Button>
  </header>
  <div class="min-h-0 flex-1 overflow-y-auto px-4 pb-4">
    {#if loaded && failed && lines.length === 0}
      <p class="text-muted-foreground">StarVault couldn't read Activity. It tries again when something changes.</p>
    {:else if loaded && lines.length === 0}
      <p class="text-muted-foreground">Nothing yet. New stars, updates and anything that happens upstream appear here.</p>
    {/if}
    {#each groups as g (g.day)}
      <h3 class="text-muted-foreground bg-background sticky top-0 m-0 pt-3 pb-1 text-[11px] font-medium tracking-wide uppercase">
        {g.day}
      </h3>
      <ul class="m-0 list-none p-0">
        {#each g.lines as l (l.id)}
          <li class="flex gap-3 py-1">
            <time class="text-muted-foreground w-16 shrink-0 whitespace-nowrap tabular-nums" datetime={l.at.toISOString()} title={exact(l.at.toISOString())}>
              {timeFmt.format(l.at)}
            </time>
            <span class="min-w-0 break-words" data-selectable>
              {l.before}{#if l.repo}{@const r = l.repo}<button
                  type="button"
                  class="text-link font-medium hover:underline"
                  onclick={() => onrepo(r.id)}>{r.name}</button
                >{/if}{l.after}
            </span>
          </li>
        {/each}
      </ul>
    {/each}
    {#if next}
      <Button size="sm" variant="ghost" class="mt-2" onclick={loadMore}>Show older</Button>
    {/if}
  </div>
</section>

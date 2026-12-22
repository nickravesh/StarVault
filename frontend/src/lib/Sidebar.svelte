<script lang="ts">
  // The sidebar (spec §2): every repo, what needs attention, and where the
  // repos come from.
  import XIcon from "@lucide/svelte/icons/x";
  import { ATTENTION, STATUS, UNFOLLOWED, UNSTARRED } from "./status";
  import { count } from "./format";
  import { SourceKind, type Problem } from "$bindings/starvault/core/domain/models";
  import type { Counts, Source } from "$bindings/starvault/core/index/models";

  type Props = {
    counts: Counts | undefined;
    sources: Source[];
    /** problems with one profile, by source id. */
    problems: Record<string, Problem | null | undefined>;
    filter: string;
    readOnly: boolean;
    onfilter: (f: string) => void;
    onstop: (s: Source) => void;
  };
  let { counts, sources, problems, filter, readOnly, onfilter, onstop }: Props = $props();

  let attention = $derived(ATTENTION.filter((s) => (counts?.byStatus[s] ?? 0) > 0));
  let profiles = $derived(sources.filter((s) => s.kind === SourceKind.SourceStars));
  let added = $derived(sources.find((s) => s.kind === SourceKind.SourceAdded));
  let addedCount = $derived(added ? (counts?.bySource[`${added.id}`] ?? 0) : 0);
  // Repos that nothing the vault follows lists any more, but that it keeps.
  let kept = $derived([
    { ...UNSTARRED, n: counts?.unstarred ?? 0 },
    { ...UNFOLLOWED, n: counts?.unfollowed ?? 0 },
  ]);
</script>

{#snippet item(f: string, label: string, n: number, glyph = "", cls = "text-muted-foreground")}
  <button type="button" class="side {filter === f ? 'bg-selection' : ''}" aria-current={filter === f} onclick={() => onfilter(f)}>
    <span class="truncate">{#if glyph}<span class={cls} aria-hidden="true">{glyph}</span>{" "}{/if}{label}</span>
    <span class="text-muted-foreground">{count(n)}</span>
  </button>
{/snippet}

<nav class="bg-sidebar overflow-y-auto border-r px-2 py-2" aria-label="Library">
  <h3>Library</h3>
  {@render item("", "All repos", counts?.total ?? 0)}
  {#each attention as s (s)}
    {@const st = STATUS[s]}
    {@render item(st.filter, st.word, counts?.byStatus[s] ?? 0, st.glyph, st.cls)}
  {/each}
  {#each kept as k (k.filter)}
    {#if k.n > 0}{@render item(k.filter, k.word, k.n, k.glyph)}{/if}
  {/each}
  {#if addedCount > 0}
    {@render item("from:added", "Added by you", addedCount, "+")}
  {/if}
  {#if profiles.length}
    <h3 class="more">Stars from</h3>
    {#each profiles as src (src.id)}
      {@const p = problems[src.id]}
      <div class="profile" title={p?.sentence}>
        {@render item(`from:@${src.login}`, `@${src.login}`, counts?.bySource[`${src.id}`] ?? 0, p ? "!" : "", "text-cant-update")}
        <button
          type="button"
          class="stop text-muted-foreground hover:text-foreground"
          aria-label="Stop following @{src.login}…"
          title="Stop following…"
          disabled={readOnly}
          onclick={() => onstop(src)}><XIcon class="size-3" aria-hidden="true" /></button
        >
      </div>
      {#if p && filter === `from:@${src.login}`}
        <p class="text-muted-foreground m-0 px-2 pb-1 text-[11px]" role="status">{p.sentence}</p>
      {/if}
    {/each}
  {/if}
</nav>

<style>
  h3 {
    margin: 0 8px 4px;
    font-size: 11px;
    font-weight: 500;
    letter-spacing: 0.025em;
    text-transform: uppercase;
    color: var(--muted-foreground);
  }
  h3:first-child {
    margin-top: 4px;
  }
  h3.more {
    margin-top: 16px;
  }
  .side {
    display: flex;
    width: 100%;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    border-radius: 6px;
    padding: 4px 8px;
    text-align: left;
  }
  .profile {
    position: relative;
  }
  .stop {
    position: absolute;
    top: 3px;
    right: 4px;
    display: none;
    border-radius: 4px;
    padding: 4px;
    background: var(--sidebar);
  }
  .profile:hover .stop,
  .profile:focus-within .stop {
    display: block;
  }
</style>

<script lang="ts">
  // View → Removed (spec §3.6): repos removed from the library, with
  // Restore (instant, no download), Delete permanently and Empty removed.
  // Ordinary ones go to the Trash after 30 days; irreplaceable ones stay
  // until they're deleted.
  import { onMount } from "svelte";
  import { Button } from "$lib/components/ui/button";
  import Confirm from "./Confirm.svelte";
  import { VS, asProblem, onChange } from "./api";
  import { bytes, date, exact, plural, relTime } from "./format";
  import { clock } from "./clock.svelte";
  import type { Removal } from "$bindings/starvault/core/index/models";

  let { onrepo, onclose }: { onrepo: (id: number) => void; onclose: () => void } = $props();

  let rows = $state<Removal[]>([]);
  let loaded = $state(false);
  let error = $state("");
  let asking = $state<{ sentence: string; confirm: string; run: () => Promise<void> } | null>(null);
  let closeButton = $state<HTMLElement | null>(null);

  let ordinary = $derived(rows.filter((r) => !r.irreplaceable));
  let ordinaryBytes = $derived(ordinary.reduce((n, r) => n + r.diskBytes, 0));

  async function load() {
    try {
      rows = await VS.Removed();
    } catch (e) {
      error = asProblem(e).sentence;
    }
    loaded = true;
  }

  onMount(() => {
    load();
    closeButton?.focus();
    return onChange(() => load());
  });

  async function run(fn: () => Promise<unknown>) {
    error = "";
    try {
      await fn();
    } catch (e) {
      error = asProblem(e).sentence;
    }
  }

  function note(r: Removal): string {
    if (r.reason === "missing") return "Its folder was deleted outside StarVault. Restore downloads it again.";
    switch (r.irreplaceable) {
      case "gone":
        return "Gone from GitHub, so this may be the only copy. It stays until you delete it.";
      case "preserved":
        return "Has preserved versions GitHub no longer has. It stays until you delete it.";
      case "changes":
        return "Has your changes. It stays until you delete it.";
    }
    if (!r.kept) return "It wasn't downloaded yet. Restore downloads it.";
    return r.trashAt ? `Goes to the Trash on ${date(r.trashAt, clock.now)}.` : "";
  }

  function deleteOne(r: Removal) {
    asking = {
      sentence: r.irreplaceable
        ? `Delete ${r.fullName} permanently? This may be the only copy that exists, and this can't be undone.`
        : `Delete ${r.fullName} permanently? This can't be undone.`,
      confirm: "Delete permanently",
      run: () => VS.DeletePermanently([r.id]),
    };
  }

  function emptyAll() {
    const kept = rows.length - ordinary.length;
    asking = {
      sentence:
        `Permanently delete ${plural(ordinary.length, "removed repo", "removed repos")}` +
        (ordinaryBytes > 0 ? ` (${bytes(ordinaryBytes)})` : "") +
        "? This can't be undone." +
        (kept > 0 ? ` ${plural(kept, "repo that may be the only copy stays", "repos that may be the only copies stay")}.` : ""),
      confirm: "Delete permanently",
      run: async () => {
        await VS.EmptyRemoved();
      },
    };
  }

  function onkeydown(e: KeyboardEvent) {
    if (e.key === "Escape" && !asking) {
      e.preventDefault();
      e.stopPropagation();
      onclose();
    }
  }
</script>

<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<section class="flex h-full min-h-0 flex-col" aria-labelledby="removed-h" {onkeydown}>
  <header class="flex items-center gap-3 border-b px-4 py-2">
    <h2 id="removed-h" class="m-0 flex-1 text-[15px] font-semibold">Removed</h2>
    {#if ordinary.length > 0}
      <Button size="sm" variant="outline" onclick={emptyAll}>
        Empty removed{ordinaryBytes > 0 ? ` (${bytes(ordinaryBytes)})` : ""}…
      </Button>
    {/if}
    <Button bind:ref={closeButton} size="sm" variant="ghost" onclick={onclose} title="Esc">Back to library</Button>
  </header>
  <div class="min-h-0 flex-1 overflow-y-auto px-4 pb-4">
    {#if error}<p class="m-0 mt-3" role="alert">{error}</p>{/if}
    {#if loaded && rows.length === 0}
      <p class="text-muted-foreground">Nothing removed. Repos you remove wait here, so you can restore them.</p>
    {/if}
    <ul class="m-0 mt-2 flex list-none flex-col gap-2 p-0">
      {#each rows as r (r.id)}
        <li class="bg-background flex items-start gap-3 rounded-md border px-3 py-2">
          <div class="min-w-0 flex-1">
            <button type="button" class="text-left font-medium hover:underline" onclick={() => onrepo(r.id)}>{r.fullName}</button>
            <p class="text-muted-foreground m-0">
              <span title={exact(r.removedAt)}>Removed {relTime(r.removedAt, clock.now)}</span
              >{#if r.diskBytes > 0}&nbsp;· {bytes(r.diskBytes)}{/if}
            </p>
            <p class="m-0">{note(r)}</p>
          </div>
          <div class="flex shrink-0 flex-col gap-1.5">
            <Button size="sm" variant="outline" onclick={() => run(() => VS.Restore([r.id]))}>Restore</Button>
            <Button size="sm" variant="ghost" onclick={() => deleteOne(r)}>Delete permanently…</Button>
          </div>
        </li>
      {/each}
    </ul>
  </div>
</section>

{#if asking}
  {@const a = asking}
  <Confirm sentence={a.sentence} confirm={a.confirm} onconfirm={() => run(a.run)} onclose={() => (asking = null)} />
{/if}

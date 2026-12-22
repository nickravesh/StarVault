<script lang="ts">
  // The detail pane with several repos selected (spec §2): what they add up
  // to, and what can be done to all of them at once.
  import { Button } from "$lib/components/ui/button";
  import { STATUS } from "./status";
  import { bytes, count, plural } from "./format";
  import { keys } from "./platform";
  import { History, Status } from "$bindings/starvault/core/domain/models";
  import type { Problem } from "$bindings/starvault/core/domain/models";
  import type { Selection } from "$bindings/starvault/core/vault/models";

  type Props = {
    selection: Selection;
    /** free space on the vault's disk, for downloads that need an OK */
    free: number;
    readOnly: boolean;
    /** what's being done to the selection now, or "" */
    busy: string;
    problem: Problem | null;
    onupdate: () => void;
    onallow: (ids: number[], history: History) => void;
    oncontinue: (ids: number[]) => void;
    onfullhistory: (ids: number[]) => void;
    onremove: () => void;
  };
  let { selection: s, free, readOnly, busy, problem, onupdate, onallow, oncontinue, onfullhistory, onremove }: Props = $props();

  const ORDER = [Status.StatusNeedsOK, Status.StatusCantUpdate, Status.StatusGone, Status.StatusUpdating, Status.StatusSafe];
  let off = $derived(readOnly || busy !== "");
  const wide = "h-auto max-w-full py-1.5 whitespace-normal";
</script>

<div class="flex flex-col gap-3 p-4">
  <div>
    <h2 class="m-0 text-[20px] leading-tight font-semibold">{count(s.total)} repos selected</h2>
    <p class="text-muted-foreground m-0 mt-0.5">
      {s.kept === 0 ? "None downloaded yet" : `${bytes(s.keptBytes)} on disk`}{#if s.kept > 0 && s.kept < s.total}, {count(s.total - s.kept)} not downloaded yet{/if}
    </p>
  </div>

  <ul class="bg-background m-0 flex list-none flex-col gap-0.5 rounded-md border px-2.5 py-2">
    {#each ORDER.filter((x) => s.byStatus[x]) as x (x)}
      <li class="flex justify-between gap-2">
        <span class="font-medium {STATUS[x].cls}"><span aria-hidden="true">{STATUS[x].glyph}</span> {STATUS[x].word}</span>
        <span class="text-muted-foreground">{count(s.byStatus[x] ?? 0)}</span>
      </li>
    {/each}
  </ul>

  {#if s.waiting.length}
    <section class="flex flex-col items-start gap-1.5">
      <p class="m-0">
        {plural(s.waiting.length, "repo waits", "repos wait")} for your OK to download.{#if free > 0}&nbsp;You have {bytes(free)} free.{/if}
      </p>
      <Button size="sm" variant="outline" class={wide} disabled={off} onclick={() => onallow(s.waiting, History.HistoryFull)}>
        Download full history (≈{bytes(s.estimates.fullBytes)})
      </Button>
      <Button size="sm" variant="outline" class={wide} disabled={off} onclick={() => onallow(s.waiting, History.HistoryCurrent)}>
        Download current version only (≈{bytes(s.estimates.currentBytes)})
      </Button>
    </section>
  {/if}
  {#if s.runaway.length}
    <section class="flex flex-col items-start gap-1.5">
      <p class="m-0">{plural(s.runaway.length, "repo is", "repos are")} held because the history keeps being rewritten on GitHub.</p>
      <Button size="sm" variant="outline" disabled={off} onclick={() => oncontinue(s.runaway)}>Keep updating</Button>
    </section>
  {/if}
  {#if s.upgradable.length}
    <section class="flex flex-col items-start gap-1.5">
      <p class="m-0">{plural(s.upgradable.length, "repo is", "repos are")} kept as current version only.</p>
      <Button size="sm" variant="outline" class={wide} disabled={off} onclick={() => onfullhistory(s.upgradable)}>
        Get full history (≈{bytes(s.upgradeBytes)} more)
      </Button>
    </section>
  {/if}

  <div class="flex flex-col gap-1.5">
    {#if s.updatable > 0}
      <Button size="sm" variant="outline" disabled={off} onclick={onupdate} title="{keys.mod}R">Update now</Button>
    {/if}
    <Button size="sm" variant="ghost" disabled={off} onclick={onremove} title="{keys.mod}{keys.del}">Remove {plural(s.total, "repo", "repos")}</Button>
  </div>
  {#if busy}<p class="text-muted-foreground m-0" role="status">{busy}</p>{/if}
  {#if problem}<p class="m-0" role="alert">{problem.sentence}</p>{/if}
</div>

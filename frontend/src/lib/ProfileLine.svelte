<script lang="ts">
  // Who a typed GitHub username is, or why it can't be found.
  import { count } from "./format";
  import type { ProfileLookup } from "./lookup.svelte";

  type Props = {
    lookup: ProfileLookup;
    center?: boolean;
    /** offline is what to say while GitHub can't be reached. */
    offline?: string;
  };
  let { lookup, center = false, offline = "" }: Props = $props();
  let avatarFailed = $state("");
</script>

<div id="who" class="flex min-h-9 items-center gap-2.5 {center ? 'justify-center' : ''}" aria-live="polite">
  {#if lookup.profile}
    {@const p = lookup.profile}
    {#if p.avatarUrl && avatarFailed !== p.avatarUrl}
      <img src={p.avatarUrl} alt="" class="size-8 rounded-full" onerror={() => (avatarFailed = p.avatarUrl)} />
    {/if}
    <span>
      {#if p.name}<b>{p.name}</b> ·{/if}
      @{p.login}
      {#if p.stars >= 0}
        · <b>{count(p.stars)}</b>
        {p.stars === 1 ? "starred repo" : "starred repos"}
      {/if}
    </span>
  {:else if lookup.problem}
    <span class={lookup.problem.code === "github.userNotFound" ? "" : "text-muted-foreground"}>{(lookup.offline && offline) || lookup.problem.sentence}</span
    >
  {:else if lookup.looking}
    <span class="text-muted-foreground">Looking up @{lookup.login}…</span>
  {:else if lookup.text.trim() && !lookup.login}
    <span class="text-muted-foreground">That doesn't look like a GitHub username.</span>
  {/if}
</div>

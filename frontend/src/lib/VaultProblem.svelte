<script lang="ts">
  // A full-window explanation when the vault can't be opened (spec §4).
  import { Button } from "$lib/components/ui/button";
  import type { Problem } from "$bindings/starvault/core/domain/models";

  type Props = {
    problem: Problem;
    onretry: () => void;
    onrebuild: () => void;
    onchoose: () => void;
    onopen: (path: string) => void;
    ondiagnose: () => void;
  };
  let { problem, onretry, onrebuild, onchoose, onopen, ondiagnose }: Props = $props();
  let rebuilding = $state(false);
</script>

<main class="flex h-full flex-col items-center justify-center gap-4 px-8 text-center">
  <p class="m-0 max-w-[520px] text-[15px]" role="alert">{problem.sentence}</p>
  <div class="flex gap-2">
    {#if problem.code === "index.corrupt"}
      <Button
        disabled={rebuilding}
        onclick={() => {
          rebuilding = true;
          onrebuild();
        }}>{rebuilding ? "Rebuilding…" : "Rebuild index"}</Button
      >
    {:else if problem.code === "vault.moved"}
      <Button onclick={() => onopen(problem.detail)}>Open it there</Button>
    {:else if problem.code !== "vault.newerFormat"}
      <Button onclick={onretry}>Try again</Button>
    {/if}
    <Button variant="outline" onclick={onchoose}>Choose another vault…</Button>
    <Button variant="ghost" onclick={ondiagnose}>Copy diagnostics…</Button>
  </div>
  {#if problem.detail}
    <details class="text-muted-foreground max-w-[520px]">
      <summary>Details for the curious</summary>
      <pre class="font-mono text-[11px] whitespace-pre-wrap" data-selectable>{problem.detail}</pre>
    </details>
  {/if}
</main>

<script lang="ts">
  // A sheet that asks before something that can't be undone, or that may
  // lose the only copy of something (spec §3.6). Cancel is the default.
  import { onMount } from "svelte";
  import { Button } from "$lib/components/ui/button";

  type Props = {
    sentence: string;
    confirm: string;
    onconfirm: () => void;
    onclose: () => void;
    // A question about something that changes nothing for good isn't red.
    destructive?: boolean;
    // A second answer that also does something, next to Cancel's side.
    other?: { label: string; run: () => void };
  };
  let { sentence, confirm, onconfirm, onclose, destructive = true, other }: Props = $props();

  let dialog = $state<HTMLDialogElement | null>(null);
  let cancelButton = $state<HTMLElement | null>(null);
  let answer: (() => void) | null = null;

  function choose(run: () => void) {
    if (!dialog?.open) return; // it's been answered: Cancel stands
    answer = run;
    dialog?.close();
  }

  onMount(() => {
    dialog?.showModal();
    cancelButton?.focus();
  });
</script>

<dialog
  bind:this={dialog}
  class="sheet w-[400px]"
  aria-describedby="confirm-text"
  onclose={() => {
    onclose();
    answer?.();
  }}
>
  <p id="confirm-text" class="m-0">{sentence}</p>
  <div class="mt-5 flex justify-end gap-2">
    {#if other}
      {@const o = other}
      <Button size="sm" variant="destructive" class="mr-auto" onclick={() => choose(o.run)}>{o.label}</Button>
    {/if}
    <Button bind:ref={cancelButton} size="sm" variant="outline" onclick={() => dialog?.close()}>Cancel</Button>
    <Button
      size="sm"
      variant={destructive ? "destructive" : "default"}
      onclick={() => choose(onconfirm)}>{confirm}</Button
    >
  </div>
</dialog>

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
  };
  let { sentence, confirm, onconfirm, onclose, destructive = true }: Props = $props();

  let dialog = $state<HTMLDialogElement | null>(null);
  let cancelButton = $state<HTMLElement | null>(null);
  let confirmed = false;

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
    if (confirmed) onconfirm();
    onclose();
  }}
>
  <p id="confirm-text" class="m-0">{sentence}</p>
  <div class="mt-5 flex justify-end gap-2">
    <Button bind:ref={cancelButton} size="sm" variant="outline" onclick={() => dialog?.close()}>Cancel</Button>
    <Button
      size="sm"
      variant={destructive ? "destructive" : "default"}
      onclick={() => {
        confirmed = true;
        dialog?.close();
      }}>{confirm}</Button
    >
  </div>
</dialog>

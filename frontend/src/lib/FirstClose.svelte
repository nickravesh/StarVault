<script lang="ts">
  // The first-close sheet (spec §3.1): asked once, both choices visible.
  // Esc keeps the window open and asks again at the next close.
  import { onMount } from "svelte";
  import { Events } from "@wailsio/runtime";
  import { Button } from "$lib/components/ui/button";
  import { ShellFirstClose } from "$bindings/events";
  import { VS, asProblem } from "./api";
  import { isMac } from "./platform";

  let dialog = $state<HTMLDialogElement | null>(null);
  let keep = $state<HTMLElement | null>(null);
  let login = $state(true);
  let hasTray = $state(true);
  let busy = $state(false);
  let error = $state("");

  onMount(() => {
    VS.Shell()
      .then((s) => (hasTray = s.hasTray))
      .catch(() => {});
    return Events.On(ShellFirstClose, () => {
      if (!dialog || dialog.open) return;
      error = "";
      dialog.showModal();
      keep?.focus();
    });
  });

  async function answer(keepRunning: boolean) {
    busy = true;
    error = "";
    try {
      await VS.AnswerFirstClose(keepRunning, keepRunning && login);
      dialog?.close();
    } catch (e) {
      error = asProblem(e).sentence;
    } finally {
      busy = false;
    }
  }

  let where = $derived(!hasTray ? "minimised" : isMac ? "from the menu bar" : "from the tray");
</script>

<dialog bind:this={dialog} class="sheet" aria-labelledby="first-close-h" aria-describedby="first-close-p">
  <h2 id="first-close-h" class="m-0 text-[15px] font-semibold">Keep your vault up to date in the background?</h2>
  <p id="first-close-p" class="text-muted-foreground m-0 mt-2">
    StarVault keeps checking your stars with the window closed, {where}, so new stars and changes are kept within the hour. You
    can quit it there any time.
  </p>
  <label class="mt-3 flex items-center gap-2">
    <input type="checkbox" bind:checked={login} />
    Also start StarVault when I log in
  </label>
  {#if error}<p class="m-0 mt-2" role="alert">{error}</p>{/if}
  <div class="mt-4 flex justify-end gap-2">
    <Button variant="outline" size="sm" disabled={busy} onclick={() => answer(false)}>Quit when I close the window</Button>
    <Button bind:ref={keep} size="sm" disabled={busy} onclick={() => answer(true)}>Keep updating</Button>
  </div>
</dialog>

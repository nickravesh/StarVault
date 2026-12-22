<script lang="ts">
  // Help → Copy Diagnostics… (spec §2): a report about StarVault for
  // someone looking into a problem. It's shown before it's copied, and
  // nothing is sent anywhere.
  import { onMount, tick } from "svelte";
  import { Clipboard } from "@wailsio/runtime";
  import { Button } from "$lib/components/ui/button";
  import { VS, asProblem } from "./api";

  let { onclose }: { onclose: () => void } = $props();

  let dialog = $state<HTMLDialogElement | null>(null);
  let copyButton = $state<HTMLElement | null>(null);
  let names = $state(false);
  let text = $state("");
  let copied = $state(false);
  let error = $state("");
  let asked = 0;

  async function load() {
    const n = ++asked;
    copied = false;
    try {
      const t = await VS.Diagnostics(names);
      // The box may have been ticked again meanwhile: show the latest only.
      if (n === asked) text = t;
    } catch (e) {
      if (n === asked) error = asProblem(e).sentence;
    }
  }

  async function copy() {
    error = "";
    try {
      await Clipboard.SetText(text);
      copied = true;
    } catch {
      error = "StarVault couldn't copy that. You can select the text instead.";
    }
  }

  onMount(() => {
    dialog?.showModal();
    load().then(() => tick().then(() => copyButton?.focus()));
  });
</script>

<dialog bind:this={dialog} class="sheet w-[640px] !max-w-[min(640px,calc(100vw-48px))]" aria-labelledby="diag-h" onclose={onclose}>
  <h2 id="diag-h" class="m-0 text-[15px] font-semibold">Diagnostics</h2>
  <p class="m-0 mt-2">
    This describes how StarVault is doing, for a problem report. Copy it and paste it where you report the problem. StarVault doesn't send it anywhere.
  </p>
  <pre
    class="bg-muted/40 mt-3 mb-0 h-[260px] overflow-auto rounded-md border p-2.5 font-mono text-[11px] leading-[1.5]"
    data-selectable
    tabindex="-1"
    aria-label="The report">{text}</pre>
  <label class="mt-3 flex items-start gap-2">
    <input
      type="checkbox"
      class="mt-0.5"
      bind:checked={names}
      onchange={() => {
        text = "";
        load();
      }}
    />
    <span>
      Include repo names
      <span class="text-muted-foreground block">Also shows which profiles you follow. Your home folder and token are never included.</span>
    </span>
  </label>
  {#if error}<p class="m-0 mt-3" role="alert">{error}</p>{/if}
  <div class="mt-5 flex items-center justify-end gap-2">
    <span class="text-muted-foreground mr-auto" role="status">{copied ? "Copied." : ""}</span>
    <Button size="sm" variant="outline" onclick={() => dialog?.close()}>Done</Button>
    <Button bind:ref={copyButton} size="sm" disabled={!text} onclick={copy}>Copy</Button>
  </div>
</dialog>

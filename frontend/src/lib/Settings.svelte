<script lang="ts">
  // Settings (spec §2, ⌘,). Phase 2 has the Behaviour section only; Vault,
  // GitHub and Advanced arrive with the features they control.
  import { onMount } from "svelte";
  import { Button } from "$lib/components/ui/button";
  import { VS, asProblem } from "./api";
  import { isMac } from "./platform";
  import type { Settings, SettingsPatch } from "$bindings/starvault/core/vault/models";

  let { onclose }: { onclose: () => void } = $props();

  let dialog = $state<HTMLDialogElement | null>(null);
  let st = $state<Settings | null>(null);
  let hasTray = $state(true);
  let error = $state("");

  onMount(() => {
    dialog?.showModal();
    VS.Settings()
      .then((s) => (st = s))
      .catch((e) => (error = asProblem(e).sentence));
    VS.Shell()
      .then((s) => (hasTray = s.hasTray))
      .catch(() => {});
  });

  async function change(patch: SettingsPatch) {
    error = "";
    try {
      st = await VS.UpdateSettings(patch);
    } catch (e) {
      error = asProblem(e).sentence;
    }
  }

  let where = $derived(!hasTray ? "minimised" : isMac ? "in the menu bar" : "in the tray");
</script>

<dialog bind:this={dialog} class="sheet w-[440px]" aria-labelledby="settings-h" onclose={onclose}>
  <h2 id="settings-h" class="m-0 text-[15px] font-semibold">Settings</h2>
  <h3 class="text-muted-foreground m-0 mt-4 mb-2 text-[11px] font-medium tracking-wide uppercase">Behaviour</h3>
  {#if st}
    <div class="flex flex-col gap-2.5">
      <label class="flex items-start gap-2">
        <input type="checkbox" class="mt-0.5" checked={st.keepRunning !== false} onchange={(e) => change({ keepRunning: e.currentTarget.checked })} />
        <span>
          Keep updating when the window is closed
          <span class="text-muted-foreground block">StarVault stays {where}. Otherwise closing the window quits it.</span>
        </span>
      </label>
      <label class="flex items-start gap-2">
        <input type="checkbox" class="mt-0.5" checked={st.startAtLogin} onchange={(e) => change({ startAtLogin: e.currentTarget.checked })} />
        <span>Start StarVault when I log in</span>
      </label>
      <label class="flex items-start gap-2">
        <input type="checkbox" class="mt-0.5" checked={st.notifications} onchange={(e) => change({ notifications: e.currentTarget.checked })} />
        <span>
          Notifications
          <span class="text-muted-foreground block">Only when a repo is gone from GitHub, can't update for a day, or updates pause for disk space.</span>
        </span>
      </label>
    </div>
  {/if}
  {#if error}<p class="m-0 mt-3" role="alert">{error}</p>{/if}
  <div class="mt-5 flex justify-end">
    <Button size="sm" onclick={() => dialog?.close()}>Done</Button>
  </div>
</dialog>

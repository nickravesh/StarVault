<script lang="ts">
  // Settings (spec §2, ⌘,): Vault, GitHub and Behaviour.
  import { onMount } from "svelte";
  import { Button } from "$lib/components/ui/button";
  import { VS, asProblem } from "./api";
  import { bytes } from "./format";
  import { isMac } from "./platform";
  import TokenSheet from "./TokenSheet.svelte";
  import { tokenLine, tokenWarning } from "./token";
  import type { Settings, SettingsPatch, TokenState, VaultInfo } from "$bindings/starvault/core/vault/models";

  type Props = { onclose: () => void; onreopen: (v: VaultInfo) => void; onrebuild: () => void };
  let { onclose, onreopen, onrebuild }: Props = $props();
  let switching = $state(false);

  let dialog = $state<HTMLDialogElement | null>(null);
  let st = $state<Settings | null>(null);
  let hasTray = $state(true);
  let error = $state("");
  let info = $state<VaultInfo | null>(null);
  // The space limit field, in GB (the same 1000-based units as bytes()).
  let limitGB = $state("");

  const GB = 1e9;

  // The GitHub token, and whether one was just removed here.
  let token = $state<TokenState | null>(null);
  let addingToken = $state(false);
  let removedToken = $state<"" | "fine" | "classic">("");

  const loadToken = () =>
    VS.Token()
      .then((t) => (token = t))
      .catch((e) => (error = asProblem(e).sentence));

  async function removeToken() {
    error = "";
    removedToken = token?.info.fineGrained ? "fine" : "classic";
    try {
      await VS.RemoveToken();
    } catch (e) {
      error = asProblem(e).sentence;
    }
    loadToken();
  }

  async function loadInfo() {
    try {
      info = (await VS.Summary()).vault;
      if (info.spaceLimit > 0) limitGB = String(Math.round(info.spaceLimit / GB));
      else if (!limitGB) limitGB = String(Math.max(1, Math.ceil((info.usedBytes * 2) / GB)));
    } catch (e) {
      error = asProblem(e).sentence;
    }
  }

  async function setLimit(on: boolean) {
    error = "";
    const n = Number(limitGB);
    if (on && !(n > 0)) {
      error = "Enter the limit in GB, for example 200.";
      return;
    }
    try {
      await VS.SetSpaceLimit(on ? Math.round(n * GB) : 0);
      await loadInfo();
    } catch (e) {
      error = asProblem(e).sentence;
    }
  }

  // useOther closes this vault and opens another existing one.
  async function useOther() {
    error = "";
    try {
      const path = await VS.ChooseFolder(info?.path ?? "");
      if (!path) return;
      switching = true;
      const v = await VS.UseVault(path);
      dialog?.close();
      onreopen(v);
    } catch (e) {
      error = asProblem(e).sentence;
    } finally {
      switching = false;
    }
  }

  // Where the vault would move, while a warning about that folder waits
  // for an answer.
  let doubtful = $state<{ path: string; warning: string } | null>(null);

  // moveVault moves the vault to a folder the user chooses; the summary
  // line shows the progress.
  async function moveVault() {
    error = "";
    doubtful = null;
    try {
      const path = await VS.ChooseFolder("");
      if (!path) return;
      const { warning } = await VS.CheckFolder(path);
      if (warning) doubtful = { path, warning };
      else await moveTo(path);
    } catch (e) {
      error = asProblem(e).sentence;
    }
  }

  async function moveTo(path: string) {
    error = "";
    doubtful = null;
    try {
      switching = true;
      await VS.MoveVault(path);
      dialog?.close();
    } catch (e) {
      error = asProblem(e).sentence;
    } finally {
      switching = false;
    }
  }

  onMount(() => {
    dialog?.showModal();
    loadInfo();
    loadToken();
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
  <h3 class="text-muted-foreground m-0 mt-4 mb-2 text-[11px] font-medium tracking-wide uppercase">Vault</h3>
  {#if info}
    <div class="flex flex-col gap-2.5">
      <p class="m-0">
        <span class="text-muted-foreground">Folder</span>
        <span class="block break-all" data-selectable>{info.path}</span>
      </p>
      <div class="flex flex-wrap gap-2">
        <Button size="sm" variant="outline" disabled={switching} onclick={moveVault}>Move vault…</Button>
        <Button size="sm" variant="outline" disabled={switching} onclick={useOther}>Use existing vault folder…</Button>
        <Button size="sm" variant="outline" onclick={onrebuild}>Rebuild index…</Button>
      </div>
      {#if doubtful}
        {@const to = doubtful}
        <div role="alert" class="flex flex-col items-start gap-2">
          <p class="m-0">{to.warning}</p>
          <div class="flex flex-wrap gap-2">
            <Button size="sm" variant="outline" onclick={moveVault}>Choose another folder…</Button>
            <Button size="sm" variant="ghost" onclick={() => moveTo(to.path)}>Move it there anyway</Button>
          </div>
        </div>
      {/if}
      <div>
        <label class="flex items-center gap-2">
          <input type="checkbox" checked={info.spaceLimit > 0} onchange={(e) => setLimit(e.currentTarget.checked)} />
          <span>Limit the vault to</span>
          <input
            type="number"
            min="1"
            aria-label="Space limit in GB"
            class="bg-background w-20 rounded-md border px-1.5 py-0.5"
            bind:value={limitGB}
            onchange={() => {
              if (info && info.spaceLimit > 0) setLimit(true);
            }}
          />
          <span>GB</span>
        </label>
        <span class="text-muted-foreground block">
          Using {bytes(info.usedBytes)} now. When the limit is reached, new repos wait for your OK; updates continue.
        </span>
      </div>
    </div>
  {/if}
  <h3 class="text-muted-foreground m-0 mt-4 mb-2 text-[11px] font-medium tracking-wide uppercase">GitHub</h3>
  {#if token}
    {@const has = token.status !== "none"}
    {@const warning = has ? tokenWarning(token) : ""}
    <div class="flex flex-col gap-2">
      <p class="m-0"><span class="text-muted-foreground">Token</span> <span class="block">{tokenLine(token)}</span></p>
      {#if warning}<p class="m-0">{warning}</p>{/if}
      {#if token.sessionOnly}<p class="text-muted-foreground m-0">This computer has nowhere safe to keep a token, so it lasts until StarVault quits.</p>{/if}
      {#if !has && removedToken}
        <p class="m-0" role="status">
          Removed from this computer. GitHub still accepts it until you
          <button type="button" class="text-link hover:underline" onclick={() => VS.OpenTokenPage(removedToken)}>revoke it there</button>.
        </p>
      {/if}
      <div class="flex flex-wrap gap-2">
        <Button size="sm" variant="outline" onclick={() => (addingToken = true)}>{has ? "Replace…" : "Add a token…"}</Button>
        {#if has}<Button size="sm" variant="outline" onclick={removeToken}>Remove</Button>{/if}
      </div>
    </div>
  {/if}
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
{#if addingToken}
  <TokenSheet
    onclose={() => {
      addingToken = false;
      removedToken = "";
      loadToken();
    }}
  />
{/if}

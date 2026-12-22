<script lang="ts">
  // Add a GitHub token (spec §3.5): make a read-only one on GitHub, paste
  // it, and see what GitHub says about it. The token goes to the core and
  // is never sent back.
  import { onMount } from "svelte";
  import { Button } from "$lib/components/ui/button";
  import { Input } from "$lib/components/ui/input";
  import { VS, asProblem } from "./api";
  import { tokenLine, tokenWarning } from "./token";
  import type { TokenState } from "$bindings/starvault/core/vault/models";

  type Props = { onclose: () => void };
  let { onclose }: Props = $props();

  let dialog = $state<HTMLDialogElement | null>(null);
  let text = $state("");
  let checking = $state(false);
  let error = $state("");
  let done = $state<TokenState | null>(null);

  onMount(() => dialog?.showModal());

  async function save() {
    if (checking || !text.trim()) return;
    checking = true;
    error = "";
    try {
      done = await VS.SetToken(text);
    } catch (e) {
      error = asProblem(e).sentence;
    } finally {
      text = "";
      checking = false;
    }
  }

  function page() {
    error = "";
    VS.OpenTokenPage("new").catch((e) => (error = asProblem(e).sentence));
  }
</script>

<dialog bind:this={dialog} class="sheet w-[480px]" aria-labelledby="token-h" {onclose}>
  <h2 id="token-h" class="m-0 text-[15px] font-semibold">Add a GitHub token</h2>
  {#if done}
    {@const warning = tokenWarning(done)}
    <p class="m-0 mt-3" role="status">{tokenLine(done)}</p>
    {#if warning}<p class="m-0 mt-2">{warning}</p>{/if}
    {#if done.sessionOnly}
      <p class="m-0 mt-2">This computer has nowhere safe to keep a token, so it lasts until StarVault quits.</p>
    {/if}
    <div class="mt-5 flex justify-end"><Button size="sm" onclick={() => dialog?.close()}>Done</Button></div>
  {:else}
    <p class="text-muted-foreground m-0 mt-2">
      With a token, GitHub answers more often, so StarVault can check every star every hour. It only needs to read public repos, and
      StarVault sends it to GitHub and nowhere else.
    </p>
    <ol class="m-0 mt-4 flex list-none flex-col gap-4 p-0">
      <li>
        <p class="m-0 font-medium">1. Create a token on GitHub</p>
        <dl class="m-0 mt-1.5 grid grid-cols-[130px_1fr] gap-x-2 gap-y-0.5">
          <dt class="text-muted-foreground">Name</dt>
          <dd class="m-0">StarVault</dd>
          <dt class="text-muted-foreground">Expiration</dt>
          <dd class="m-0">Any. After it, you make a new one.</dd>
          <dt class="text-muted-foreground">Repository access</dt>
          <dd class="m-0">Public repositories only</dd>
          <dt class="text-muted-foreground">Permissions</dt>
          <dd class="m-0">None</dd>
        </dl>
        <Button size="sm" variant="outline" class="mt-2" onclick={page}>Open GitHub's token page</Button>
      </li>
      <li>
        <form
          onsubmit={(e) => {
            e.preventDefault();
            save();
          }}
        >
          <label class="m-0 block font-medium" for="token">2. Paste it here</label>
          <Input
            id="token"
            type="password"
            bind:value={text}
            placeholder="github_pat_…"
            autocomplete="off"
            spellcheck={false}
            aria-invalid={!!error}
            aria-describedby="token-error"
            class="mt-1.5 h-8 text-[13px] md:text-[13px]"
          />
          <p id="token-error" class="m-0 mt-1.5 min-h-5" role="alert">{error}</p>
          <div class="mt-1 flex justify-end gap-2">
            <Button type="button" size="sm" variant="outline" onclick={() => dialog?.close()}>Cancel</Button>
            <Button type="submit" size="sm" disabled={!text.trim() || checking}>{checking ? "Checking…" : "Check and save"}</Button>
          </div>
        </form>
      </li>
    </ol>
  {/if}
</dialog>

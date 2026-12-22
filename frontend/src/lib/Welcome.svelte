<script lang="ts">
  // First run (spec §3.1): one question, then the folder and an honest
  // estimate of the space, then "Start keeping my stars".
  import { onMount, untrack } from "svelte";
  import { Button } from "$lib/components/ui/button";
  import { Input } from "$lib/components/ui/input";
  import ProfileLine from "./ProfileLine.svelte";
  import { VS, asProblem } from "./api";
  import { ProfileLookup, breakdown } from "./lookup.svelte";
  import { bytes, tildePath } from "./format";
  import type { Problem } from "$bindings/starvault/core/domain/models";
  import type { FolderSpace, VaultInfo } from "$bindings/starvault/core/vault/models";

  let { oncreated }: { oncreated: (v: VaultInfo, firstRun: boolean) => void } = $props();

  const lookup = new ProfileLookup();
  let profile = $derived(lookup.profile);
  let estimate = $derived(lookup.estimate);
  let folder = $state("");
  let home = $state("");
  let space = $state<FolderSpace | null>(null);
  let creating = $state(false);
  let createProblem = $state<Problem | null>(null);
  let input = $state<HTMLInputElement | null>(null);

  onMount(() => {
    input?.focus();
    VS.DefaultFolder().then((d) => {
      folder = d;
      home = d.replace(/[/\\][^/\\]+$/, "");
      checkFolder();
    });
  });

  async function checkFolder() {
    space = await VS.CheckFolder(folder);
    if (space.path) folder = space.path;
  }

  async function chooseFolder() {
    const chosen = await VS.ChooseFolder(folder).catch(() => "");
    if (chosen) {
      folder = chosen;
      await checkFolder();
    }
  }

  async function openExisting() {
    const chosen = await VS.ChooseFolder("").catch(() => "");
    if (!chosen) return;
    creating = true;
    createProblem = null;
    try {
      oncreated(await VS.OpenVault(chosen), false);
    } catch (e) {
      createProblem = asProblem(e);
    } finally {
      creating = false;
    }
  }

  // Start when online (story 1.4): pressed while GitHub can't be reached, it
  // starts by itself once the lookup gets through. Another name, or a name
  // GitHub doesn't know, calls it off.
  let waitingFor = $state("");
  let waiting = $derived(!!waitingFor && waitingFor === lookup.login);
  $effect(() => {
    if (!waitingFor) return;
    if (!waiting || (lookup.problem && !lookup.offline)) waitingFor = "";
    else if (profile) {
      waitingFor = "";
      untrack(start);
    }
  });

  async function start() {
    if (lookup.offline && !profile && !space?.problem) {
      waitingFor = lookup.login ?? "";
      return;
    }
    if (!profile || creating || space?.problem) return;
    creating = true;
    createProblem = null;
    try {
      const limit = limitOn && Number(limitGB) > 0 ? Math.round(Number(limitGB) * 1e9) : 0;
      oncreated(await VS.CreateVault(folder, profile.login, limit), true);
    } catch (e) {
      createProblem = asProblem(e);
    } finally {
      creating = false;
    }
  }

  // The space limit offer (spec §3.1): when the estimate is more than a
  // quarter of the free space. The field is in GB, 1000-based like bytes().
  let limitOn = $state(false);
  let limitGB = $state("");
  let offerLimit = $derived(
    !!estimate && !!space && !space.problem && space.offerLimitAbove > 0 && estimate.breakdown.totalBytes > space.offerLimitAbove,
  );
  function offerLimitOn() {
    if (!space) return;
    limitOn = true;
    if (!limitGB) limitGB = String(Math.max(1, Math.round(space.offerLimitAbove / 1e9)));
  }

  let usable = $derived(space ? Math.max(0, space.free - space.margin) : 0);
  let tooBig = $derived(!!estimate && !!space && !space.problem && space.free > 0 && estimate.breakdown.totalBytes > usable);
</script>

<main class="flex h-full flex-col items-center justify-center overflow-y-auto px-6 py-10">
  <div class="flex w-full max-w-[560px] flex-col items-center gap-4 text-center">
    <p class="text-muted-foreground m-0 text-[15px]">
      A copy of every repo you've starred, on your own disk, kept up to date, and kept even if GitHub loses it.
    </p>
    <h1 class="m-0 text-[28px] font-semibold">Whose stars should StarVault keep?</h1>

    <form
      class="flex w-full flex-col items-center gap-3"
      onsubmit={(e) => {
        e.preventDefault();
        start();
      }}
    >
      <label for="login" class="sr-only">GitHub username</label>
      <Input
        id="login"
        bind:ref={input}
        bind:value={lookup.text}
        placeholder="GitHub username"
        autocomplete="off"
        autocapitalize="off"
        spellcheck={false}
        class="h-10 max-w-[360px] text-center text-base md:text-base"
        aria-describedby="who"
        aria-invalid={!!lookup.problem && !lookup.offline}
      />

      <ProfileLine
        {lookup}
        center
        offline={waiting
          ? `StarVault will start keeping the stars of @${lookup.login} as soon as you're back online.`
          : "Can't reach GitHub. StarVault can start as soon as you're back online."}
      />

      <div class="text-muted-foreground">
        Kept in <b class="text-foreground" data-selectable>{tildePath(folder, home)}</b>
        {#if space && !space.problem && space.free > 0}· {bytes(space.free)} free{/if}
        · <button type="button" class="text-link hover:underline" onclick={chooseFolder}>Change…</button>
        · <button type="button" class="text-link hover:underline" onclick={openExisting}>I already have a vault…</button>
      </div>
      {#if space?.problem}
        <p class="m-0" role="alert">{space.problem.sentence}</p>
      {:else if space?.warning}
        <p class="m-0" role="status">{space.warning}</p>
      {/if}

      {#if profile && estimate}
        <p class="text-muted-foreground m-0" aria-live="polite">
          {#if estimate.problem}
            {estimate.problem.sentence} StarVault works out the space as it goes.
          {:else if estimate.breakdown.repos === 0 && estimate.done}
            @{profile.login} hasn't starred anything yet.
          {:else if estimate.breakdown.repos === 0}
            Working out the space…
          {:else}
            {breakdown(estimate)}
          {/if}
        </p>
        {#if tooBig && space}
          <p class="m-0">
            That's more than StarVault will use here: {bytes(space.free)} free, and it keeps {bytes(space.margin)} free for your
            computer. Repos that don't fit wait until there's room.
            <button type="button" class="text-link hover:underline" onclick={chooseFolder}>Choose another folder…</button>
          </p>
        {/if}
        {#if offerLimit && !limitOn}
          <p class="m-0">
            That's more than a quarter of your free space.
            <button type="button" class="text-link hover:underline" onclick={offerLimitOn}>Set a space limit…</button>
          </p>
        {:else if limitOn}
          <div class="flex flex-col items-center gap-1">
            <div class="flex items-center gap-2">
            <label class="flex items-center gap-2">
              Limit the vault to
              <input
                type="number"
                min="1"
                aria-label="Space limit in GB"
                class="bg-background w-20 rounded-md border px-1.5 py-0.5"
                bind:value={limitGB}
              />
              GB
            </label>
            <button type="button" class="text-link hover:underline" onclick={() => (limitOn = false)}>No limit</button>
            </div>
            <span class="text-muted-foreground">Once it's reached, new repos wait for your OK. You can change it in Settings.</span>
          </div>
        {/if}
      {/if}

      {#if waiting && !profile}
        <Button type="button" size="lg" variant="outline" class="mt-2" onclick={() => (waitingFor = "")}>Don't start</Button>
      {:else}
        <Button type="submit" size="lg" class="mt-2" disabled={(!profile && !lookup.offline) || creating || !!space?.problem}>
          {creating ? "Starting…" : lookup.offline && !profile ? "Start when online" : "Start keeping my stars"}
        </Button>
      {/if}
      {#if createProblem}
        <p class="m-0" role="alert">{createProblem.sentence}</p>
      {/if}
    </form>

    <p class="text-muted-foreground m-0 mt-4">
      No account needed. StarVault only reads public information from GitHub and sends nothing anywhere else.
    </p>
  </div>
</main>

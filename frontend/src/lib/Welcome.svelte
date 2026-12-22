<script lang="ts">
  // First run (spec §3.1): one question, then the folder and an honest
  // estimate of the space, then "Start keeping my stars".
  import { onMount } from "svelte";
  import { Button } from "$lib/components/ui/button";
  import { Input } from "$lib/components/ui/input";
  import { VS, asProblem, onChange } from "./api";
  import { normalizeLogin } from "./login";
  import { bytes, count, plural, tildePath } from "./format";
  import type { Problem, Profile } from "$bindings/starvault/core/domain/models";
  import type { Estimate, FolderSpace, VaultInfo } from "$bindings/starvault/core/vault/models";

  let { oncreated }: { oncreated: (v: VaultInfo, firstRun: boolean) => void } = $props();

  let text = $state("");
  let profile = $state<Profile | null>(null);
  let lookupProblem = $state<Problem | null>(null);
  let looking = $state(false);
  let estimate = $state<Estimate | null>(null);
  let folder = $state("");
  let home = $state("");
  let space = $state<FolderSpace | null>(null);
  let creating = $state(false);
  let createProblem = $state<Problem | null>(null);
  let input = $state<HTMLInputElement | null>(null);
  let avatarFailed = $state(false);

  let login = $derived(normalizeLogin(text));
  let seq = 0;

  onMount(() => {
    input?.focus();
    VS.DefaultFolder().then((d) => {
      folder = d;
      home = d.replace(/[/\\][^/\\]+$/, "");
      checkFolder();
    });
    return onChange((c) => {
      if (profile && c.estimate && c.estimate.toLowerCase() === profile.login.toLowerCase()) loadEstimate();
    });
  });

  // Look the user up once the text is a well-formed login and typing
  // has paused for 600 ms.
  $effect(() => {
    const l = login;
    const mine = ++seq;
    profile = null;
    avatarFailed = false;
    estimate = null;
    lookupProblem = null;
    createProblem = null;
    if (!l) {
      looking = false;
      return;
    }
    looking = true;
    const timer = setTimeout(async () => {
      try {
        const p = await VS.LookupProfile(l);
        if (mine !== seq) return;
        profile = p;
        loadEstimate();
      } catch (e) {
        if (mine === seq) lookupProblem = asProblem(e);
      } finally {
        if (mine === seq) looking = false;
      }
    }, 600);
    return () => clearTimeout(timer);
  });

  async function loadEstimate() {
    if (!profile) return;
    const mine = seq;
    try {
      const e = await VS.Estimate(profile.login);
      if (mine === seq) estimate = e;
    } catch {
      // The estimate is a courtesy; starting works without it.
    }
  }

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

  async function start() {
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

  function breakdown(e: Estimate): string {
    const b = e.breakdown;
    const parts = [plural(b.fullCount, "repo with full history", "repos with full history")];
    if (b.currentCount > 0) {
      parts.push(`${plural(b.currentCount, "large one", "large ones")} as current version only (kept if deleted, not if rewritten)`);
    }
    if (b.heldCount > 0) {
      parts.push(`${plural(b.heldCount, "very large one waits", "very large ones wait")} for your OK`);
    }
    const head = e.done ? `About ${bytes(b.totalBytes)}` : `So far about ${bytes(b.totalBytes)}`;
    return `${head}: ${parts.join(", ")}.`;
  }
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
        bind:value={text}
        placeholder="GitHub username"
        autocomplete="off"
        autocapitalize="off"
        spellcheck={false}
        class="h-10 max-w-[360px] text-center text-base md:text-base"
        aria-describedby="who"
        aria-invalid={!!lookupProblem}
      />

      <div id="who" class="flex min-h-9 items-center gap-2.5" aria-live="polite">
        {#if profile}
          {#if profile.avatarUrl && !avatarFailed}
            <img src={profile.avatarUrl} alt="" class="size-8 rounded-full" onerror={() => (avatarFailed = true)} />
          {/if}
          <span>
            {#if profile.name}<b>{profile.name}</b> ·{/if}
            @{profile.login} ·
            <b>{count(profile.stars)}</b>
            {profile.stars === 1 ? "starred repo" : "starred repos"}
          </span>
        {:else if lookupProblem}
          <span class={lookupProblem.code === "github.userNotFound" ? "" : "text-muted-foreground"}>{lookupProblem.sentence}</span>
        {:else if looking}
          <span class="text-muted-foreground">Looking up @{login}…</span>
        {:else if text.trim() && !login}
          <span class="text-muted-foreground">That doesn't look like a GitHub username.</span>
        {/if}
      </div>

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

      <Button type="submit" size="lg" class="mt-2" disabled={!profile || creating || !!space?.problem}>
        {creating ? "Starting…" : "Start keeping my stars"}
      </Button>
      {#if createProblem}
        <p class="m-0" role="alert">{createProblem.sentence}</p>
      {/if}
    </form>

    <p class="text-muted-foreground m-0 mt-4">
      No account needed. StarVault only reads public information from GitHub and sends nothing anywhere else.
    </p>
  </div>
</main>

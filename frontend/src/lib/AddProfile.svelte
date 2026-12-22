<script lang="ts">
  // Add → GitHub profile… (story 1.4): follow another profile's stars.
  import { onDestroy, onMount } from "svelte";
  import { Button } from "$lib/components/ui/button";
  import { Input } from "$lib/components/ui/input";
  import ProfileLine from "./ProfileLine.svelte";
  import { VS, asProblem } from "./api";
  import { ProfileLookup, breakdown } from "./lookup.svelte";
  import { bytes, count } from "./format";
  import type { Problem } from "$bindings/starvault/core/domain/models";

  type Props = {
    /** free is the space StarVault may still use on the vault's disk. */
    free: number;
    /** followed are the logins the vault already follows. */
    followed: string[];
    onadded: (login: string) => void;
    onclose: () => void;
  };
  let { free, followed, onadded, onclose }: Props = $props();

  const lookup = new ProfileLookup();
  let dialog = $state<HTMLDialogElement | null>(null);
  let input = $state<HTMLInputElement | null>(null);
  let adding = $state(false);
  let problem = $state<Problem | null>(null);
  let added = "";

  let profile = $derived(lookup.profile);
  let estimate = $derived(lookup.estimate);
  let already = $derived(!!profile && followed.some((l) => l.toLowerCase() === profile.login.toLowerCase()));
  let tooBig = $derived(!!estimate && free > 0 && estimate.breakdown.totalBytes > free);

  onMount(() => {
    dialog?.showModal();
    input?.focus();
  });
  onDestroy(() => {
    // What was read for a profile that wasn't added isn't kept.
    if (profile && !added) VS.ForgetEstimate(profile.login);
  });

  async function add() {
    if (!profile || already || adding) return;
    adding = true;
    problem = null;
    try {
      await VS.AddSource(profile.login);
      added = profile.login;
      dialog?.close();
    } catch (e) {
      problem = asProblem(e);
    } finally {
      adding = false;
    }
  }
</script>

<dialog
  bind:this={dialog}
  class="sheet w-[460px]"
  aria-labelledby="add-profile-h"
  onclose={() => {
    if (added) onadded(added);
    onclose();
  }}
>
  <form
    class="flex flex-col gap-3"
    onsubmit={(e) => {
      e.preventDefault();
      add();
    }}
  >
    <h2 id="add-profile-h" class="m-0 text-[15px] font-semibold">Add a GitHub profile</h2>
    <p class="text-muted-foreground m-0">StarVault keeps the repos this person has starred, and the ones they star later.</p>
    <Input
      bind:ref={input}
      bind:value={lookup.text}
      placeholder="GitHub username"
      aria-label="GitHub username"
      aria-describedby="who"
      aria-invalid={!!lookup.problem && !lookup.offline}
      autocomplete="off"
      autocapitalize="off"
      spellcheck={false}
      class="h-8 text-[13px] md:text-[13px]"
    />
    <ProfileLine {lookup} />
    {#if profile && already}
      <p class="m-0">Your vault already keeps the stars of @{profile.login}.</p>
    {:else if profile && estimate}
      <p class="text-muted-foreground m-0" aria-live="polite">
        {#if estimate.inVault > 0}{count(estimate.inVault)} already in your vault.{/if}
        {#if estimate.problem}
          {estimate.problem.sentence} StarVault works out the space as it goes.
        {:else if estimate.breakdown.repos > 0}
          {breakdown(estimate)}
        {:else if !estimate.done}
          Working out the space…
        {:else if estimate.inVault > 0}
          Nothing more to download.
        {:else}
          @{profile.login} hasn't starred anything yet.
        {/if}
      </p>
      {#if tooBig}
        <p class="m-0">That's more than the {bytes(free)} StarVault can still use on this disk. Repos that don't fit wait until there's room.</p>
      {/if}
    {/if}
    {#if problem}<p class="m-0" role="alert">{problem.sentence}</p>{/if}
    <div class="mt-2 flex justify-end gap-2">
      <Button type="button" size="sm" variant="outline" onclick={() => dialog?.close()}>Cancel</Button>
      <Button type="submit" size="sm" disabled={!profile || already || adding}>{adding ? "Adding…" : "Keep these stars"}</Button>
    </div>
  </form>
</dialog>

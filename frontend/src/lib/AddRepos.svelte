<script lang="ts">
  // Add → Repos… (story 1.4): keep repos by name or address, without a
  // star. Several can be pasted; a link dropped on the window opens it too.
  import { onMount } from "svelte";
  import { Button } from "$lib/components/ui/button";
  import { VS, asProblem } from "./api";
  import { bytes, count, plural } from "./format";
  import { hasMod, keys } from "./platform";
  import { History, Hold } from "$bindings/starvault/core/domain/models";
  import type { Problem } from "$bindings/starvault/core/domain/models";
  import type { AddResult, RepoCandidate } from "$bindings/starvault/core/vault/models";

  type Props = {
    text: string;
    /** free is the space StarVault may still use on the vault's disk. */
    free: number;
    onadded: (r: AddResult) => void;
    onclose: () => void;
  };
  let { text = $bindable(), free, onadded, onclose }: Props = $props();

  let dialog = $state<HTMLDialogElement | null>(null);
  let field = $state<HTMLTextAreaElement | null>(null);
  let found = $state<RepoCandidate[]>([]);
  let foundFor = $state("");
  let looking = $state(false);
  let adding = $state(false);
  let problem = $state<Problem | null>(null);
  let choice = $state<"" | History>("");
  let result: AddResult | null = null;
  let seq = 0;

  onMount(() => {
    dialog?.showModal();
    field?.focus();
  });

  // Look the repos up once typing has paused for 600 ms.
  $effect(() => {
    const t = text.trim();
    const mine = ++seq;
    problem = null;
    looking = !!t;
    if (!t) {
      found = [];
      foundFor = "";
      return;
    }
    const timer = setTimeout(async () => {
      try {
        const cs = await VS.LookupRepos(t);
        if (mine !== seq) return;
        found = cs ?? [];
        foundFor = t;
      } catch (e) {
        if (mine === seq) problem = asProblem(e);
      } finally {
        if (mine === seq) looking = false;
      }
    }, 600);
    return () => clearTimeout(timer);
  });

  let ready = $derived(foundFor === text.trim() && !looking);
  let addable = $derived(found.filter((c) => c.state === "new" || c.state === "removed"));
  let fresh = $derived(addable.filter((c) => c.state === "new"));
  const need = (c: RepoCandidate, h: "" | History) =>
    (h || c.history) === History.HistoryCurrent ? c.estimates.currentBytes : c.estimates.fullBytes;
  const sum = (h: "" | History) => fresh.filter((c) => h || c.hold === Hold.HoldNone).reduce((n, c) => n + need(c, h), 0);
  let total = $derived(sum(choice));
  let options = $derived([
    { value: "" as const, label: "Let StarVault decide", hint: "full history, unless a repo is very large" },
    { value: History.HistoryFull, label: "Full history", hint: `about ${bytes(sum(History.HistoryFull))}` },
    { value: History.HistoryCurrent, label: "Current version only", hint: `about ${bytes(sum(History.HistoryCurrent))}` },
  ]);

  function outcome(c: RepoCandidate): string {
    switch (c.state) {
      case "inVault":
        return "Already in your vault";
      case "removed":
        return "In Removed; it comes back";
      case "new":
        if (c.hold === Hold.HoldSize && !choice) return "Very large: waits for your OK";
        return `About ${bytes(need(c, choice))}`;
      default:
        return c.problem?.sentence ?? "";
    }
  }

  async function add() {
    if (!ready || adding || addable.length === 0) return;
    adding = true;
    problem = null;
    try {
      result = await VS.AddRepos(text, choice as History);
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
  class="sheet w-[520px]"
  aria-labelledby="add-repos-h"
  onclose={() => {
    if (result) onadded(result);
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
    <h2 id="add-repos-h" class="m-0 text-[15px] font-semibold">Add repos</h2>
    <textarea
      bind:this={field}
      bind:value={text}
      rows="3"
      class="border-input bg-background focus-visible:border-ring focus-visible:ring-ring/50 w-full resize-none rounded-md border px-2.5 py-1.5 outline-none focus-visible:ring-[3px]"
      placeholder="owner/repo or a GitHub address, one per line"
      aria-label="Repos to add, one per line"
      autocomplete="off"
      autocapitalize="off"
      spellcheck={false}
      onkeydown={(e) => {
        if (e.key === "Enter" && hasMod(e)) {
          e.preventDefault();
          add();
        }
      }}
    ></textarea>

    <div class="min-h-5" aria-live="polite">
      {#if found.length}
        <ul class="m-0 max-h-[34vh] list-none overflow-y-auto p-0" aria-label="Repos found">
          {#each found as c (c.input + c.fullName)}
            <li class="flex items-baseline justify-between gap-x-3 py-1 {c.state === 'problem' ? 'flex-col' : ''}">
              <span class="max-w-full min-w-0 truncate" title={c.description || c.input}>
                {#if c.fullName}<b class="font-medium">{c.fullName}</b>{:else}{c.input}{/if}
                {#if c.description}<span class="text-muted-foreground"> · {c.description}</span>{/if}
              </span>
              <span class="text-muted-foreground {c.state === 'problem' ? '' : 'shrink-0'}">{outcome(c)}</span>
            </li>
          {/each}
        </ul>
      {:else if looking}
        <p class="text-muted-foreground m-0">Looking…</p>
      {/if}
    </div>

    {#if fresh.length}
      <fieldset class="m-0 flex flex-col gap-1 border-0 p-0">
        <legend class="sr-only">What to keep</legend>
        {#each options as o (o.value)}
          <label class="flex items-baseline gap-2">
            <input type="radio" name="history" value={o.value} checked={choice === o.value} onchange={() => (choice = o.value)} />
            <span>{o.label} <span class="text-muted-foreground">({o.hint})</span></span>
          </label>
        {/each}
      </fieldset>
      {#if free > 0 && total > free}
        <p class="m-0">That's more than the {bytes(free)} StarVault can still use on this disk. Repos that don't fit wait until there's room.</p>
      {/if}
    {/if}
    {#if problem}<p class="m-0" role="alert">{problem.sentence}</p>{/if}

    <div class="mt-1 flex justify-end gap-2">
      <Button type="button" size="sm" variant="outline" onclick={() => dialog?.close()}>Cancel</Button>
      <Button type="submit" size="sm" title="{keys.mod}{keys.ret}" disabled={!ready || adding || addable.length === 0}>
        {adding ? "Adding…" : addable.length > 1 ? `Add ${count(addable.length)} repos` : "Add repo"}
      </Button>
    </div>
    <span class="sr-only" aria-live="polite">{ready && addable.length ? `${plural(addable.length, "repo", "repos")} to add` : ""}</span>
  </form>
</dialog>

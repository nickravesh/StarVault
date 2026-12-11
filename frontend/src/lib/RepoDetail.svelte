<script lang="ts">
  // The detail pane (spec §2): name and description, the status sentence,
  // the facts, and the actions. Return opens, ⌥⌘R shows the folder.
  import { Button } from "$lib/components/ui/button";
  import { STATUS, sentence } from "./status";
  import { bytes, date, exact, splitName } from "./format";
  import { clock } from "./clock.svelte";
  import { keys } from "./platform";
  import { History } from "$bindings/starvault/core/domain/models";
  import type { Problem } from "$bindings/starvault/core/domain/models";
  import type { Progress, RepoView } from "$bindings/starvault/core/vault/models";
  import type { Opener } from "$bindings/starvault/core/platform/models";

  type Props = {
    repo: RepoView;
    progress: Progress | undefined;
    editor: Opener | undefined;
    fileManager: string;
    hint: boolean;
    problem: Problem | null;
    onopen: () => void;
    onreveal: () => void;
    ongithub: () => void;
  };
  let { repo, progress, editor, fileManager, hint, problem, onopen, onreveal, ongithub }: Props = $props();

  let st = $derived(STATUS[repo.status]);
  let n = $derived(splitName(repo.fullName));
  let kept = $derived(!!repo.path && !!repo.updatedAt);
  let openLabel = $derived(!editor || editor.id === "system" ? "Open folder" : `Open in ${editor.name}`);
  let from = $derived(
    repo.sources.map((s) => (s === "added" ? "Added by you" : "@" + s.replace(/^stars:/, ""))).join(", "),
  );
</script>

<div class="flex flex-col gap-3 p-4">
  <div>
    <h2 class="m-0 text-[20px] leading-tight font-semibold break-words" data-selectable>{n.name}</h2>
    <p class="text-muted-foreground m-0 mt-0.5 break-words" data-selectable>
      {n.owner}{#if repo.description}&nbsp;· {repo.description}{/if}
    </p>
  </div>

  <div class="bg-background rounded-md border px-2.5 py-2" aria-live="polite">
    <span class="font-medium {st?.cls ?? ''}"><span aria-hidden="true">{st?.glyph}</span> {st?.word}</span>.
    {sentence(repo, progress, clock.now)}
  </div>

  {#if hint && kept}
    <p class="bg-selection m-0 rounded-md px-2.5 py-1.5">
      Try it: press Return to open {n.name} {editor && editor.id !== "system" ? "in your editor" : `in ${fileManager}`}.
    </p>
  {/if}

  <dl class="m-0 grid grid-cols-[88px_1fr] gap-x-2 gap-y-1">
    <dt class="text-muted-foreground">History</dt>
    <dd class="m-0">{repo.history === History.HistoryCurrent ? "Current version only" : "Full history"}</dd>
    <dt class="text-muted-foreground">Size</dt>
    <dd class="m-0">
      {#if repo.sizeBytes > 0}{repo.sizeIsEstimate ? `About ${bytes(repo.sizeBytes)} (estimate)` : `${bytes(repo.sizeBytes)} on disk`}{:else}—{/if}
    </dd>
    {#if repo.defaultBranch}
      <dt class="text-muted-foreground">Branch</dt>
      <dd class="m-0" data-selectable>{repo.defaultBranch}</dd>
    {/if}
    {#if repo.language}
      <dt class="text-muted-foreground">Language</dt>
      <dd class="m-0">{repo.language}</dd>
    {/if}
    {#if from}
      <dt class="text-muted-foreground">From</dt>
      <dd class="m-0">{from}</dd>
    {/if}
    {#if repo.starredAt}
      <dt class="text-muted-foreground">Starred</dt>
      <dd class="m-0" title={exact(repo.starredAt)}>{date(repo.starredAt, clock.now)}</dd>
    {/if}
    {#if kept}
      <dt class="text-muted-foreground">Folder</dt>
      <dd class="m-0 break-all" data-selectable>{repo.folder}</dd>
    {/if}
    {#if repo.topics.length}
      <dt class="text-muted-foreground">Topics</dt>
      <dd class="m-0">{repo.topics.join(", ")}</dd>
    {/if}
  </dl>

  <div class="flex flex-col gap-1.5">
    <Button size="sm" disabled={!kept} onclick={onopen} title="Return">
      {openLabel}
    </Button>
    <Button size="sm" variant="outline" disabled={!kept} onclick={onreveal} title="{keys.alt}{keys.mod}R">
      Show in {fileManager}
    </Button>
    <Button size="sm" variant="ghost" onclick={ongithub}>View on GitHub</Button>
  </div>
  {#if problem}
    <p class="m-0" role="alert">{problem.sentence}</p>
  {/if}
  {#if repo.problemDetail && repo.status !== "safe"}
    <details class="text-muted-foreground">
      <summary>Details for the curious</summary>
      <pre class="font-mono text-[11px] break-words whitespace-pre-wrap" data-selectable>{repo.problemDetail}</pre>
    </details>
  {/if}
</div>

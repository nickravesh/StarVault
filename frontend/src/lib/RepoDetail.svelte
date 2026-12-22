<script lang="ts">
  // The detail pane (spec §2): name and description, the status sentence
  // and its clauses, the facts, the actions, and preserved versions.
  // Return opens, ⌥⌘R shows the folder, ⌘R updates now.
  import { Clipboard } from "@wailsio/runtime";
  import { Button } from "$lib/components/ui/button";
  import Changes from "./Changes.svelte";
  import Readme from "./Readme.svelte";
  import { PRESERVED, STATUS, clauses, refName, sourceNames, sentence } from "./status";
  import { bytes, date, exact, relTime, splitName } from "./format";
  import { clock } from "./clock.svelte";
  import { keys } from "./platform";
  import { History, Hold, Status } from "$bindings/starvault/core/domain/models";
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
    /** free space on the vault's disk, for a held repo's figures */
    free: number;
    /** the vault is read-only: in use elsewhere, or its drive missing */
    readOnly: boolean;
    /** the vault's folder can't be reached */
    missing: boolean;
    onopen: () => void;
    onreveal: () => void;
    ongithub: () => void;
    onupdate: () => void;
    onswitch: () => void;
    onmove: () => void;
    onallow: (history: History) => void;
    oncancel: () => void;
    onfullhistory: () => void;
    onremove: () => void;
    onrestore: () => void;
    onopenversion: (id: number) => void;
    oncloseversion: (id: number) => void;
    /** add the repos it uses as submodules */
    onsubmodules: () => void;
    /** show the README larger */
    onreadme: () => void;
  };
  let {
    repo,
    progress,
    editor,
    fileManager,
    hint,
    problem,
    free,
    readOnly,
    missing,
    onopen,
    onreveal,
    ongithub,
    onupdate,
    onswitch,
    onmove,
    onallow,
    oncancel,
    onfullhistory,
    onremove,
    onrestore,
    onopenversion,
    oncloseversion,
    onsubmodules,
    onreadme,
  }: Props = $props();

  // The repo whose changes are listed; another one starts closed.
  let changesOf = $state<number | null>(null);

  let copied = $state<number | null>(null);
  async function copy(id: number, commit: string) {
    try {
      await Clipboard.SetText(commit);
    } catch {
      await navigator.clipboard?.writeText(commit);
    }
    copied = id;
    setTimeout(() => {
      if (copied === id) copied = null;
    }, 1500);
  }

  let removed = $derived(!!repo.removedAt);
  let st = $derived(STATUS[repo.status]);
  let n = $derived(splitName(repo.fullName));
  let kept = $derived(!!repo.path && !!repo.updatedAt);
  let openLabel = $derived(!editor || editor.id === "system" ? "Open folder" : `Open in ${editor.name}`);
  let extra = $derived(clauses(repo, clock.now));
  let failing = $derived(!!repo.problemCode && repo.status !== Status.StatusGone && !repo.downloading);
  // A held repo the user can allow (spec §3.3); a runaway repo continues.
  let allowable = $derived(
    repo.status === Status.StatusNeedsOK &&
      [Hold.HoldSize, Hold.HoldOversized, Hold.HoldSpaceLimit, Hold.HoldRunaway].includes(repo.hold),
  );
  let cancellable = $derived(
    (!!repo.allowed && !kept && repo.status !== Status.StatusNeedsOK) || repo.upgradeRequested,
  );
  // Get full history (spec §3.9): a kept current-only repo still on GitHub.
  let upgradable = $derived(
    kept && repo.history === History.HistoryCurrent && !repo.upgradeRequested && repo.status !== Status.StatusGone,
  );
  let from = $derived(sourceNames(repo.sources));
</script>

<div class="flex min-h-full flex-col gap-3 p-4">
  <div>
    <h2 class="m-0 text-[20px] leading-tight font-semibold break-words" data-selectable>{n.name}</h2>
    <p class="text-muted-foreground m-0 mt-0.5 break-words" data-selectable>
      {n.owner}{#if repo.description}&nbsp;· {repo.description}{/if}
    </p>
  </div>

  {#if removed}
    <div class="bg-background rounded-md border px-2.5 py-2" aria-live="polite">
      <span class="font-medium">Removed</span>. It waits in View → Removed until you restore or delete it.
      <div class="mt-1.5"><Button size="sm" variant="outline" disabled={readOnly} onclick={onrestore}>Restore</Button></div>
    </div>
  {:else}
  <div class="bg-background rounded-md border px-2.5 py-2" aria-live="polite">
    <span class="font-medium {st?.cls ?? ''}"><span aria-hidden="true">{st?.glyph}</span> {st?.word}</span>.
    {sentence(repo, progress, clock.now, free)}
    {#each extra as c (c.text)}
      <p class="m-0 mt-1.5">{c.text}</p>
      {#if c.action === "switch"}
        <Button size="sm" variant="outline" class="mt-1.5" disabled={readOnly || repo.downloading} onclick={onswitch}>Switch to GitHub's version</Button>
      {:else if c.action === "move"}
        <Button size="sm" variant="outline" class="mt-1.5" disabled={readOnly || repo.downloading} onclick={onmove}>Move folder</Button>
      {:else if c.action === "changes"}
        {@const shown = changesOf === repo.id}
        <Button size="sm" variant="outline" class="mt-1.5" disabled={missing} aria-expanded={shown} onclick={() => (changesOf = shown ? null : repo.id)}>
          {shown ? "Hide changes" : "Show changes"}
        </Button>
        {#if shown && !missing}<Changes id={repo.id} stamp="{repo.folderState} {repo.updatedAt} {repo.lastCheckedAt}" />{/if}
      {:else if c.action === "submodules"}
        <Button size="sm" variant="outline" class="mt-1.5" disabled={readOnly} onclick={onsubmodules}>Add {repo.submodules === 1 ? "it" : "them"} to your vault</Button>
      {/if}
    {/each}
    {#if failing}
      <Button size="sm" variant="outline" class="mt-1.5" disabled={readOnly} onclick={onupdate}>Try again</Button>
    {/if}
    {#if allowable && repo.hold === Hold.HoldRunaway}
      <Button size="sm" variant="outline" class="mt-1.5" disabled={readOnly} onclick={() => onallow(repo.history)}>Keep updating</Button>
    {:else if allowable}
      <div class="mt-1.5 flex flex-col items-start gap-1.5">
        <Button
          size="sm"
          variant="outline"
          class="h-auto max-w-full py-1.5 whitespace-normal"
          disabled={readOnly}
          onclick={() => onallow(History.HistoryFull)}
        >
          Download full history (≈{bytes(repo.estimates.fullBytes)})
        </Button>
        <Button
          size="sm"
          variant="outline"
          class="h-auto max-w-full py-1.5 whitespace-normal"
          disabled={readOnly}
          onclick={() => onallow(History.HistoryCurrent)}
        >
          Download current version only (≈{bytes(repo.estimates.currentBytes)})
        </Button>
      </div>
    {:else if cancellable}
      <Button size="sm" variant="outline" class="mt-1.5" disabled={readOnly} onclick={oncancel}>Cancel</Button>
    {:else if upgradable}
      <Button size="sm" variant="outline" class="mt-1.5" disabled={readOnly || repo.downloading} onclick={onfullhistory}>
        Get full history (≈{bytes(Math.max(repo.estimates.fullBytes - repo.estimates.currentBytes, 0))} more)
      </Button>
    {/if}
  </div>
  {/if}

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
    {#if repo.lastCheckedAt && repo.status !== Status.StatusGone}
      <dt class="text-muted-foreground">Checked</dt>
      <dd class="m-0" title={exact(repo.lastCheckedAt)}>{relTime(repo.lastCheckedAt, clock.now)}</dd>
    {/if}
  </dl>

  <div class="flex flex-col gap-1.5">
    <Button size="sm" disabled={!kept || missing} onclick={onopen} title="Return">
      {openLabel}
    </Button>
    <Button size="sm" variant="outline" disabled={!kept || missing} onclick={onreveal} title="{keys.alt}{keys.mod}R">
      Show in {fileManager}
    </Button>
    <Button size="sm" variant="ghost" onclick={ongithub}>View on GitHub</Button>
    {#if kept && !failing && repo.status !== Status.StatusGone}
      <Button size="sm" variant="ghost" disabled={readOnly || repo.downloading} onclick={onupdate} title="{keys.mod}R"
        >Update now</Button
      >
    {/if}
    {#if !removed}
      <Button size="sm" variant="ghost" disabled={readOnly} onclick={onremove} title="{keys.mod}{keys.del}">Remove</Button>
    {/if}
  </div>
  {#if problem}
    <p class="m-0" role="alert">{problem.sentence}</p>
  {/if}
  {#if repo.preserved.length}
    <section aria-labelledby="preserved-h">
      <h3 id="preserved-h" class="m-0 mb-1 font-medium">
        Preserved versions
        <span class="text-muted-foreground font-normal">· {repo.preserved.length}{repo.preservedBytes > 0 ? `, ${bytes(repo.preservedBytes)}` : ""}</span>
      </h3>
      <ul class="m-0 flex list-none flex-col gap-1.5 p-0">
        {#each repo.preserved as p (p.id)}
          <li class="bg-background rounded-md border px-2.5 py-1.5">
            <div class="flex items-baseline justify-between gap-2">
              <span class="truncate" data-selectable>{refName(p.originalRef)}</span>
              <span class="text-muted-foreground shrink-0" title={exact(p.preservedAt)}>{date(p.preservedAt, clock.now)}</span>
            </div>
            <div class="text-muted-foreground">{PRESERVED[p.kind] ?? p.kind}</div>
            {#if p.openedPath}
              <div class="text-muted-foreground break-words">
                Open as <span data-selectable title={p.openedPath}>{p.openedPath.split("/").at(-1)}</span>, using {bytes(p.openedBytes)}
              </div>
            {/if}
            <div class="flex flex-wrap items-center gap-x-3">
              <button
                type="button"
                class="text-link hover:underline disabled:opacity-50 disabled:hover:no-underline"
                disabled={!kept || missing || (readOnly && !p.openedPath)}
                onclick={() => onopenversion(p.id)}>Open</button
              >
              {#if p.openedPath}
                <button
                  type="button"
                  class="text-link hover:underline disabled:opacity-50 disabled:hover:no-underline"
                  disabled={readOnly}
                  title="Deletes its folder. The version stays preserved."
                  onclick={() => oncloseversion(p.id)}>Close</button
                >
              {/if}
              <span class="flex-1"></span>
              <button type="button" class="text-link hover:underline" title={p.commit} onclick={() => copy(p.id, p.commit)}>
                {copied === p.id ? "Copied" : "Copy commit ID"}
              </button>
            </div>
          </li>
        {/each}
      </ul>
      <p class="text-muted-foreground m-0 mt-1.5">Each opens as a folder of its own, so this repo's folder stays as it is.</p>
    </section>
  {/if}
  {#if repo.problemDetail && repo.status !== "safe"}
    <details class="text-muted-foreground">
      <summary>Details for the curious</summary>
      <pre class="font-mono text-[11px] break-words whitespace-pre-wrap" data-selectable>{repo.problemDetail}</pre>
    </details>
  {/if}
  {#if kept && !removed && !missing}
    <Readme id={repo.id} name={repo.fullName} updatedAt={repo.updatedAt ?? ""} ontoggle={onreadme} />
  {/if}
</div>

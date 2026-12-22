<script lang="ts">
  // The library (spec §2): Find, sidebar, list, detail pane, summary line,
  // and Activity in place of the list and detail pane (⌘Y).
  import { onMount, tick } from "svelte";
  import { Events } from "@wailsio/runtime";
  import { SvelteMap } from "svelte/reactivity";
  import { Input } from "$lib/components/ui/input";
  import { Button } from "$lib/components/ui/button";
  import SearchIcon from "@lucide/svelte/icons/search";
  import RepoList from "./RepoList.svelte";
  import RepoDetail from "./RepoDetail.svelte";
  import ActivityView from "./Activity.svelte";
  import RemovedView from "./Removed.svelte";
  import Confirm from "./Confirm.svelte";
  import SettingsDialog from "./Settings.svelte";
  import { VS, asProblem, onChange, onProgress } from "./api";
  import { ATTENTION, STATUS, UNSTARRED } from "./status";
  import { pausedUntil, summaryLine, type Action, type Sample } from "./summary";
  import { clock } from "./clock.svelte";
  import { ShellCommand } from "$bindings/events";
  import { PauseChoice } from "$bindings/starvault/core/vault/models";
  import { bytes, count, plural } from "./format";
  import { hasMod, keys } from "./platform";
  import { Status } from "$bindings/starvault/core/domain/models";
  import type { Problem } from "$bindings/starvault/core/domain/models";
  import { Sort } from "$bindings/starvault/core/index/models";
  import type { Progress, RepoView, Summary, VaultInfo } from "$bindings/starvault/core/vault/models";
  import type { Opener } from "$bindings/starvault/core/platform/models";

  type Props = { vault: VaultInfo; firstRun: boolean; onreopen: (v: VaultInfo) => void };
  let { vault, firstRun, onreopen }: Props = $props();

  let summary = $state<Summary | null>(null);
  let revision = $state(0);
  let filter = $state("");
  let find = $state("");
  let sort = $state<Sort>(Sort.SortStarred);
  let total = $state(0);
  let notes = $state<string[]>([]);
  let selectedId = $state<number | null>(null);
  let selected = $state<RepoView | null>(null);
  let actionProblem = $state<Problem | null>(null);
  let openers = $state<Opener[]>([]);
  let hintFor = $state<number | null>(null);
  let hintDone = false;
  // The revision at which the summary first counted a Safe repo. The hint
  // waits until the list's rows are at least that new: before then they
  // still show that repo as Updating, and the hint couldn't find it on screen.
  let hintRevision: number | null = null;
  let samples: Sample[] = [];
  let bannerSeen = $state(0);
  let view = $state<"library" | "activity" | "removed">("library");
  // What an action just did, for 10 seconds: after Remove, with Undo for the
  // repos in ids (spec §3.6).
  let notice = $state<{ text: string; ids: number[] } | null>(null);
  let noticeTimer: ReturnType<typeof setTimeout> | undefined;
  // A question before something that can't be undone or may lose the only
  // copy of something.
  let asking = $state<{ sentence: string; confirm: string; run: () => void; destructive?: boolean } | null>(null);
  let settingsOpen = $state(false);
  let pauseMenu = $state(false);
  let pauseArea = $state<HTMLElement | null>(null);
  const progress = new SvelteMap<number, Progress>();

  let list = $state<RepoList | null>(null);
  let findInput = $state<HTMLInputElement | null>(null);

  let query = $derived([filter, find.trim()].filter(Boolean).join(" "));
  let editor = $derived(openers[0]);
  let fileManager = $derived(openers.find((o) => o.id === "system")?.name ?? "Finder");
  let line = $derived(summary ? summaryLine(summary, samples, clock.now, firstRun) : { text: "" });
  let paused = $derived(summary ? pausedUntil(summary, clock.now) : null);
  let listing = $derived(summary?.listings.find((l) => !l.done));
  let bannerKey = $derived(`starvault.currentOnlySeen.${vault.id}`);

  onMount(() => {
    VS.Openers().then((o) => (openers = o));
    bannerSeen = Number(localStorage.getItem(bannerKey) ?? 0);
    refresh();
    const offChange = onChange((c) => {
      refresh();
      if (selectedId !== null && (c.repoIds.length === 0 || c.repoIds.includes(selectedId))) loadSelected();
    });
    const offProgress = onProgress((p) => progress.set(p.repoId, p));
    const offCommand = Events.On(ShellCommand, (e) => command(e.data));
    return () => {
      offChange();
      offProgress();
      offCommand();
    };
  });

  async function refresh() {
    try {
      const s = await VS.Summary();
      summary = s;
      revision = s.revision;
      const now = Date.now();
      samples = [...samples.filter((x) => now - x.t < 60_000), { t: now, kept: s.counts.keptBytes }];
      for (const id of [...progress.keys()]) if (!s.active.includes(id)) progress.delete(id);
      if (firstRun && !hintDone && hintRevision === null && (s.counts.byStatus[Status.StatusSafe] ?? 0) > 0) {
        hintRevision = s.revision;
      }
    } catch {
      // The next change event tries again.
    }
  }

  // On first run, the first safe repo is selected with a hint (spec §3.1).
  async function showHint() {
    if (hintDone || selectedId !== null) {
      hintDone = true;
      return;
    }
    hintDone = true;
    const visible = list?.firstLoaded((r) => r.status === Status.StatusSafe);
    if (visible) {
      select(visible.id);
      list?.scrollToIndex(visible.index);
      hintFor = visible.id;
      return;
    }
    try {
      const page = await VS.ListRepos({ query: "is:safe", sort: Sort.SortStarred, offset: 0, limit: 1 });
      if (page.rows[0] && selectedId === null) {
        select(page.rows[0].id);
        hintFor = page.rows[0].id;
      }
    } catch {
      // No hint, then.
    }
  }

  function select(id: number) {
    if (id === selectedId) return;
    selectedId = id;
    actionProblem = null;
    loadSelected();
  }

  async function loadSelected() {
    const id = selectedId;
    if (id === null) return;
    try {
      const r = await VS.Repo(id);
      if (id === selectedId) selected = r;
    } catch {
      if (id === selectedId) selected = null;
    }
  }

  async function act(fn: () => Promise<void>) {
    actionProblem = null;
    try {
      await fn();
    } catch (e) {
      actionProblem = asProblem(e);
    }
  }

  // Return can come before the selected repo's details have loaded (right
  // after the first-run hint selects it), so wait for them, not drop it.
  async function open() {
    const id = selectedId;
    if (id === null) return;
    if (selected?.id !== id) await loadSelected();
    if (openers.length === 0) openers = await VS.Openers().catch(() => []);
    const opener = openers[0];
    if (id !== selectedId || selected?.id !== id || !selected.path || !opener) return;
    if (hintFor === id) hintFor = null;
    act(() => VS.Open(id, opener.id));
  }

  function reveal() {
    if (!selected || !selected.path) return;
    const id = selected.id;
    act(() => VS.Reveal(id));
  }

  function github() {
    if (!selected) return;
    const id = selected.id;
    act(() => VS.OpenOnGitHub(id));
  }

  // remove moves repos to Removed. A repo that may be the only copy asks
  // first; the others don't, because Undo brings them back.
  async function remove(ids: number[], confirmed = false) {
    actionProblem = null;
    // The selection moves to the next repo, as in a file manager.
    const next = selectedId !== null && ids.includes(selectedId) ? (list?.neighbour(selectedId) ?? null) : null;
    try {
      const res = await VS.Remove(ids, confirmed);
      if (res.removed.length === 0) {
        say(ids.length === 1 ? "That repo is no longer in your library." : "Those repos are no longer in your library.");
        return;
      }
      if (selectedId !== null && res.removed.includes(selectedId)) {
        if (next !== null && !res.removed.includes(next)) select(next);
        else {
          selectedId = null;
          selected = null;
        }
      }
      const text = res.removed.length === 1 ? `Removed ${res.names[0]}.` : `Removed ${plural(res.removed.length, "repo", "repos")}.`;
      say(text, res.removed);
      if (res.problem) actionProblem = res.problem;
      tick().then(() => list?.focus());
    } catch (e) {
      const p = asProblem(e);
      if (p.code === "repo.irreplaceable") {
        asking = { sentence: p.sentence, confirm: "Remove", run: () => remove(ids, true) };
      } else {
        actionProblem = p;
      }
    }
  }

  // say shows a notice at the bottom of the window, with Undo for ids.
  function say(text: string, ids: number[] = []) {
    notice = { text, ids };
    clearTimeout(noticeTimer);
    noticeTimer = setTimeout(() => (notice = null), 10_000);
  }

  function undoRemove() {
    if (!notice) return;
    const ids = notice.ids;
    notice = null;
    clearTimeout(noticeTimer);
    act(async () => {
      await VS.Restore(ids);
      select(ids[0]);
    });
  }

  function emptyRemoved() {
    const n = summary?.counts.removedBytes ?? 0;
    asking = {
      sentence: `Permanently delete the repos in Removed${n > 0 ? ` (${bytes(n)})` : ""}? Repos that may be the only copy stay. This can't be undone.`,
      confirm: "Delete permanently",
      run: () => act(async () => void (await VS.EmptyRemoved())),
    };
  }

  function setFilter(f: string) {
    filter = f;
    view = "library";
    tick().then(() => list?.focus());
  }

  // command runs a menu command (shell:command) or its shortcut.
  function command(name: string) {
    switch (name) {
      case "settings":
        settingsOpen = true;
        return;
      case "activity":
      case "removed":
        view = view === name ? "library" : name;
        if (view === "library") tick().then(() => list?.focus());
        return;
      case "removeSelected": {
        // Not while typing: there ⌘⌫ deletes text.
        const el = document.activeElement as HTMLElement | null;
        if (settingsOpen || asking || view !== "library" || el?.closest("input, textarea, [contenteditable]")) return;
        if (selectedId !== null) remove([selectedId]);
        return;
      }
      case "updateSelected":
        if (selectedId !== null) {
          const id = selectedId;
          act(() => VS.UpdateNow([id]));
        }
        return;
      case "updateAll":
        act(() => VS.UpdateNow([]));
        return;
      case "verifyVault":
        act(() => VS.VerifyVault());
        return;
      case "rebuildIndex":
        settingsOpen = false;
        askRebuild();
        return;
    }
  }

  // askRebuild asks before Rebuild index (Help → Rebuild Index…).
  function askRebuild() {
    asking = {
      sentence:
        "Rebuild the index? StarVault reads every repo's folder in the vault again. Nothing in the vault changes, and the old index is kept aside.",
      confirm: "Rebuild",
      destructive: false,
      run: () => act(async () => onreopen(await VS.RebuildIndex())),
    };
  }

  function runAction(a: Action) {
    if (a.resume) act(() => VS.Resume());
    else if (a.settings) settingsOpen = true;
    else if (a.largest) {
      setFilter("");
      sort = Sort.SortSize;
    } else if (a.emptyRemoved) emptyRemoved();
    else if (a.cancelMove) act(() => VS.CancelMove());
    else if (a.filter) setFilter(a.filter);
  }

  function pause(choice: PauseChoice) {
    pauseMenu = false;
    act(async () => {
      await VS.Pause(choice);
    });
  }

  // From Activity: show the repo in the library, selected.
  function showRepo(id: number) {
    view = "library";
    select(id);
    tick().then(() => list?.focus());
  }

  function onkeydown(e: KeyboardEvent) {
    const target = e.target as HTMLElement | null;
    const inFind = target === findInput;
    const inOtherField = !inFind && !!target?.closest("input, textarea, select, [contenteditable]");
    const onButton = !!target?.closest("button, a, summary");

    if (hasMod(e) && !e.altKey && e.key.toLowerCase() === "f") {
      e.preventDefault();
      findInput?.focus();
      findInput?.select();
      return;
    }
    if (hasMod(e) && e.altKey && e.code === "KeyR") {
      e.preventDefault();
      reveal();
      return;
    }
    // Where there's a native menu (macOS) it takes these first; elsewhere
    // the window handles them.
    if (hasMod(e) && !e.altKey) {
      const k = e.key.toLowerCase();
      const name =
        k === "r"
          ? e.shiftKey
            ? "updateAll"
            : "updateSelected"
          : k === "y"
            ? "activity"
            : k === ","
              ? "settings"
              : e.key === "Backspace" && !inFind && !inOtherField
                ? "removeSelected"
                : "";
      if (name) {
        e.preventDefault();
        command(name);
        return;
      }
    }
    if (settingsOpen) return;
    if (view !== "library") return;
    if (inOtherField) return;
    switch (e.key) {
      case "ArrowDown":
      case "ArrowUp":
        if (onButton && !inFind) return;
        e.preventDefault();
        list?.move(e.key === "ArrowDown" ? 1 : -1);
        return;
      case "PageDown":
      case "PageUp":
        if (inFind) return;
        e.preventDefault();
        list?.move((e.key === "PageDown" ? 1 : -1) * (list?.pageRows() ?? 10));
        return;
      case "Home":
      case "End":
        if (inFind || onButton) return;
        e.preventDefault();
        list?.moveTo(e.key === "Home" ? 0 : Number.MAX_SAFE_INTEGER);
        return;
      case "Enter":
        if (onButton) return;
        e.preventDefault();
        open();
        return;
      case "Escape":
        if (inFind) {
          e.preventDefault();
          if (find) find = "";
          else list?.focus();
        }
        return;
    }
    // Type-to-find: a printable key while the list has focus starts a Find.
    if (!inFind && !onButton && e.key.length === 1 && !e.metaKey && !e.ctrlKey && !e.altKey && e.key !== " ") {
      e.preventDefault();
      find += e.key;
      tick().then(() => findInput?.focus());
    }
  }

  let counts = $derived(summary?.counts);
  let attention = $derived(ATTENTION.filter((s) => (counts?.byStatus[s] ?? 0) > 0));
  let unstarred = $derived(counts?.unstarred ?? 0);
  let showBanner = $derived(!!counts && counts.currentOnly > bannerSeen);

  function dismissBanner() {
    if (!counts) return;
    bannerSeen = counts.currentOnly;
    localStorage.setItem(bannerKey, String(bannerSeen));
  }

  let emptyText = $derived.by(() => {
    if (total > 0 || !summary) return "";
    if (find.trim() || filter) return `No repos match “${query}”.`;
    if (listing) return "Finding your stars…";
    const src = vault.sources[0];
    return src ? `@${src.login} hasn't starred anything yet.` : "No repos yet.";
  });
</script>

<svelte:window
  {onkeydown}
  onpointerdown={(e) => {
    if (pauseMenu && !pauseArea?.contains(e.target as Node)) pauseMenu = false;
  }}
/>

<div class="grid h-full grid-rows-[auto_auto_minmax(0,1fr)] auto-rows-auto">
  <header class="flex items-center gap-3 border-b px-3 py-2">
    <div class="text-muted-foreground w-[188px] truncate font-medium" title={vault.path}>{vault.name}</div>
    <div class="relative mx-auto w-full max-w-[440px]">
      <SearchIcon class="text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2" aria-hidden="true" />
      <Input
        bind:ref={findInput}
        bind:value={find}
        type="search"
        placeholder="Find in vault"
        aria-label="Find in vault"
        title="{keys.mod}F"
        autocomplete="off"
        spellcheck={false}
        class="h-7 pl-8 text-[13px] md:text-[13px]"
      />
    </div>
    <div class="w-[188px]"></div>
  </header>

  <div>
    {#if showBanner && counts}
      <div class="bg-banner flex items-center gap-3 border-b px-4 py-2">
        <p class="m-0 flex-1">
          {plural(counts.currentOnly, "large repo is", "large repos are")} kept as current version only (today's files, without
          past commits), to save about {bytes(counts.currentOnlySavedBytes)}. They're kept if deleted from GitHub, but not if
          their history is rewritten.
        </p>
        <Button size="sm" variant="ghost" onclick={() => setFilter("is:current-only")}>See which</Button>
        <Button
          size="sm"
          variant="ghost"
          onclick={() => {
            dismissBanner();
            act(() => VS.GetFullHistory([]));
          }}>Get full history (≈{bytes(counts.currentOnlySavedBytes)} more)</Button
        >
        <Button size="sm" variant="ghost" onclick={dismissBanner}>OK</Button>
      </div>
    {/if}
    {#if notes.length}
      <p class="text-muted-foreground m-0 border-b px-4 py-1.5">{notes.join(" ")}</p>
    {/if}
  </div>

  <div class="grid min-h-0 grid-cols-[200px_minmax(0,1fr)_320px]">
    <nav class="bg-sidebar overflow-y-auto border-r px-2 py-2" aria-label="Library">
      <h3 class="text-muted-foreground m-0 mx-2 mt-1 mb-1 text-[11px] font-medium tracking-wide uppercase">Library</h3>
      <button type="button" class="side {filter === '' ? 'bg-selection' : ''}" aria-current={filter === ""} onclick={() => setFilter("")}>
        <span>All repos</span><span class="text-muted-foreground">{count(counts?.total ?? 0)}</span>
      </button>
      {#each attention as s (s)}
        {@const st = STATUS[s]}
        <button
          type="button"
          class="side {filter === st.filter ? 'bg-selection' : ''}"
          aria-current={filter === st.filter}
          onclick={() => setFilter(st.filter)}
        >
          <span><span class={st.cls} aria-hidden="true">{st.glyph}</span> {st.word}</span>
          <span class="text-muted-foreground">{count(counts?.byStatus[s] ?? 0)}</span>
        </button>
      {/each}
      {#if unstarred > 0}
        <button
          type="button"
          class="side {filter === UNSTARRED.filter ? 'bg-selection' : ''}"
          aria-current={filter === UNSTARRED.filter}
          onclick={() => setFilter(UNSTARRED.filter)}
        >
          <span><span class="text-muted-foreground" aria-hidden="true">{UNSTARRED.glyph}</span> {UNSTARRED.word}</span>
          <span class="text-muted-foreground">{count(unstarred)}</span>
        </button>
      {/if}
      {#if vault.sources.length}
        <h3 class="text-muted-foreground m-0 mx-2 mt-4 mb-1 text-[11px] font-medium tracking-wide uppercase">Stars from</h3>
        {#each vault.sources as src (src.id)}
          {@const f = `from:@${src.login}`}
          <button type="button" class="side {filter === f ? 'bg-selection' : ''}" aria-current={filter === f} onclick={() => setFilter(f)}>
            <span class="truncate">@{src.login}</span>
            {#if vault.sources.length === 1}<span class="text-muted-foreground">{count(counts?.total ?? 0)}</span>{/if}
          </button>
        {/each}
      {/if}
    </nav>

    {#if view === "activity"}
      <div class="col-span-2 min-h-0">
        <ActivityView onrepo={showRepo} onclose={() => command("activity")} />
      </div>
    {:else if view === "removed"}
      <div class="col-span-2 min-h-0">
        <RemovedView onrepo={showRepo} onclose={() => command("removed")} />
      </div>
    {/if}
    <section class="relative min-h-0 {view !== 'library' ? 'hidden' : ''}" aria-label="Repos">
      <RepoList
        bind:this={list}
        {query}
        {sort}
        {revision}
        {selectedId}
        {progress}
        onselect={select}
        onopen={open}
        onsort={(s) => (sort = s)}
        onpage={(t, n, rev) => {
          total = t;
          notes = n;
          if (!hintDone && hintRevision !== null && rev >= hintRevision) showHint();
        }}
      />
      {#if emptyText}
        <div class="text-muted-foreground pointer-events-none absolute inset-x-0 top-16 px-8 text-center">{emptyText}</div>
      {/if}
    </section>

    <aside class="bg-pane min-h-0 overflow-y-auto border-l {view !== 'library' ? 'hidden' : ''}" aria-label="Details">
      {#if selected}
        <RepoDetail
          repo={selected}
          progress={progress.get(selected.id)}
          {editor}
          {fileManager}
          hint={hintFor === selected.id}
          problem={actionProblem}
          onopen={open}
          onreveal={reveal}
          ongithub={github}
          onupdate={() => command("updateSelected")}
          onswitch={() => {
            const id = selected!.id;
            act(() => VS.SwitchToGitHubsVersion(id));
          }}
          onmove={() => {
            const id = selected!.id;
            act(() => VS.MoveFolder(id));
          }}
          free={summary?.disk.free ?? 0}
          readOnly={!!summary?.mode}
          missing={summary?.mode === "missing"}
          onallow={(h) => {
            const id = selected!.id;
            act(() => VS.Allow([id], h));
          }}
          oncancel={() => {
            const id = selected!.id;
            act(() => VS.Cancel(id));
          }}
          onfullhistory={() => {
            const id = selected!.id;
            act(() => VS.GetFullHistory([id]));
          }}
          onremove={() => remove([selected!.id])}
          onrestore={() => {
            const id = selected!.id;
            act(() => VS.Restore([id]));
          }}
        />
      {:else}
        <p class="text-muted-foreground m-0 p-4">Select a repo to see it here.</p>
      {/if}
    </aside>
  </div>

  {#if actionProblem && (!selected || view !== "library")}
    <!-- With a repo's details showing, the problem is said there. -->
    <div class="bg-background flex items-center gap-3 border-t px-4 py-1.5" role="alert">
      <span class="min-w-0 flex-1">{actionProblem.sentence}</span>
      <button type="button" class="text-muted-foreground shrink-0 hover:underline" onclick={() => (actionProblem = null)}>Dismiss</button>
    </div>
  {/if}
  {#if notice}
    <div class="bg-background flex items-center gap-3 border-t px-4 py-1.5" role="status">
      <span class="min-w-0 truncate">{notice.text}</span>
      {#if notice.ids.length}
        <button type="button" class="text-link shrink-0 hover:underline" onclick={undoRemove}>Undo</button>
      {/if}
      <span class="flex-1"></span>
      <button type="button" class="text-muted-foreground shrink-0 hover:underline" onclick={() => (notice = null)}>Dismiss</button>
    </div>
  {/if}
  <footer class="bg-sidebar text-muted-foreground relative flex items-center gap-2 border-t px-4 py-1.5">
    <button
      type="button"
      class="min-w-0 truncate text-left hover:underline"
      aria-live="polite"
      title="Show Activity ({keys.mod}Y)"
      onclick={() => command("activity")}>{line.text}</button
    >
    {#each line.actions ?? [] as a (a.label)}
      <button type="button" class="text-link shrink-0 hover:underline" onclick={() => runAction(a)}>{a.label}</button>
    {/each}
    <span class="flex-1"></span>
    <span bind:this={pauseArea} class="contents">
      {#if !paused}
        <button
          type="button"
          class="shrink-0 hover:underline"
          aria-haspopup="menu"
          aria-expanded={pauseMenu}
          onclick={() => (pauseMenu = !pauseMenu)}>Pause updates</button
        >
      {/if}
      {#if pauseMenu}
        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <div
          class="bg-background absolute right-3 bottom-8 z-10 flex flex-col rounded-md border p-1 shadow-lg"
          role="menu"
          tabindex="-1"
          onfocusout={(e) => {
            if (!e.currentTarget.contains(e.relatedTarget as Node)) pauseMenu = false;
          }}
          onkeydown={(e) => {
            if (e.key === "Escape") pauseMenu = false;
          }}
        >
          <!-- svelte-ignore a11y_autofocus -->
          <button type="button" role="menuitem" class="menuitem" autofocus onclick={() => pause(PauseChoice.PauseHour)}>For 1 hour</button>
          <button type="button" role="menuitem" class="menuitem" onclick={() => pause(PauseChoice.PauseTomorrow)}>Until tomorrow</button>
          <button type="button" role="menuitem" class="menuitem" onclick={() => pause(PauseChoice.PauseResumed)}>Until I resume</button>
        </div>
      {/if}
    </span>
  </footer>
</div>

{#if settingsOpen}
  <SettingsDialog
    onclose={() => (settingsOpen = false)}
    {onreopen}
    onrebuild={() => {
      settingsOpen = false;
      askRebuild();
    }}
  />
{/if}
{#if asking}
  {@const a = asking}
  <Confirm
    sentence={a.sentence}
    confirm={a.confirm}
    destructive={a.destructive ?? true}
    onconfirm={a.run}
    onclose={() => (asking = null)}
  />
{/if}

<style>
  .side {
    display: flex;
    width: 100%;
    justify-content: space-between;
    gap: 8px;
    padding: 4px 8px;
    border-radius: 6px;
    text-align: left;
  }
  .side:hover:not(.bg-selection) {
    background: var(--accent);
  }
  .menuitem {
    padding: 4px 10px;
    border-radius: 4px;
    text-align: left;
    color: var(--foreground);
  }
  .menuitem:hover,
  .menuitem:focus-visible {
    background: var(--selection);
    outline: none;
  }
</style>

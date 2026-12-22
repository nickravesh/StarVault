<script lang="ts">
  // The library (spec §2): Find, sidebar, list, detail pane, summary line,
  // and Activity in place of the list and detail pane (⌘Y).
  import { onMount, tick, untrack } from "svelte";
  import { Clipboard, Events } from "@wailsio/runtime";
  import { SvelteMap } from "svelte/reactivity";
  import { Input } from "$lib/components/ui/input";
  import { Button } from "$lib/components/ui/button";
  import SearchIcon from "@lucide/svelte/icons/search";
  import RepoList, { type Pick } from "./RepoList.svelte";
  import RepoDetail from "./RepoDetail.svelte";
  import BulkDetail from "./BulkDetail.svelte";
  import Readme from "./Readme.svelte";
  import { loadColumns, saveColumns } from "./columns";
  import ActivityView from "./Activity.svelte";
  import RemovedView from "./Removed.svelte";
  import Confirm from "./Confirm.svelte";
  import SettingsDialog from "./Settings.svelte";
  import Sidebar from "./Sidebar.svelte";
  import MenuButton from "./MenuButton.svelte";
  import AddProfile from "./AddProfile.svelte";
  import AddRepos from "./AddRepos.svelte";
  import TokenSheet from "./TokenSheet.svelte";
  import { tokenNotice } from "./token";
  import { droppedText, takesDrop } from "./drop";
  import { VS, asProblem, onChange, onProgress } from "./api";
  import { pausedUntil, summaryLine, type Action, type Sample } from "./summary";
  import { clock } from "./clock.svelte";
  import { ShellCommand } from "$bindings/events";
  import { PauseChoice } from "$bindings/starvault/core/vault/models";
  import { bytes, count, plural } from "./format";
  import { hasMod, keys } from "./platform";
  import { History, SourceKind, Status } from "$bindings/starvault/core/domain/models";
  import type { Problem } from "$bindings/starvault/core/domain/models";
  import { Sort, type Source } from "$bindings/starvault/core/index/models";
  import type { AddResult, Progress, RepoView, Selection, Summary, VaultInfo } from "$bindings/starvault/core/vault/models";
  import type { Opener } from "$bindings/starvault/core/platform/models";
  import type { ActivityEntry } from "$bindings/starvault/core/index/models";
  import { activityCSV } from "./activity";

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
  // Every selected repo. selectedId is the one the keyboard moves from, and
  // anchor the one a ⇧-click's range starts at.
  let chosen = $state.raw<ReadonlySet<number>>(new Set());
  let anchor: number | null = null;
  let many = $derived(chosen.size > 1);
  let selection = $state<Selection | null>(null);
  let busy = $state("");
  let columns = $state(loadColumns());
  // The README over the library, as with Quick Look: Space opens and closes
  // it, and the arrow keys still move through the list behind it.
  let reading = $state(false);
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
  // What an action just did, for 10 seconds, with Undo if it can be undone
  // (spec §3.6).
  let notice = $state<{ text: string; undo?: () => Promise<void> } | null>(null);
  // Whether the note about other people's code was shown, once ever.
  let codeNoteSeen = true;
  let noticeTimer: ReturnType<typeof setTimeout> | undefined;
  // A question before something that can't be undone or may lose the only
  // copy of something.
  type Question = {
    sentence: string;
    confirm: string;
    run: () => void;
    destructive?: boolean;
    /** other is a second answer that also does something. */
    other?: { label: string; run: () => void };
  };
  let asking = $state<Question | null>(null);
  let settingsOpen = $state(false);
  let adding = $state<"" | "profile" | "repos" | "token">("");
  let addText = $state("");
  let dropping = $state(false);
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
    loadOpeners();
    VS.Settings()
      .then((s) => (codeNoteSeen = s.codeNoteSeen))
      .catch(() => {});
    bannerSeen = Number(localStorage.getItem(bannerKey) ?? 0);
    refresh();
    const offChange = onChange((c) => {
      refresh();
      if (selectedId !== null && (c.repoIds.length === 0 || c.repoIds.includes(selectedId))) loadSelected();
      if (many && (c.repoIds.length === 0 || c.repoIds.some((id) => chosen.has(id)))) loadSelection();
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
    choose(new Set([id]), id);
    anchor = id;
  }

  // choose selects repos; lead is the one the keyboard moves from.
  function choose(ids: ReadonlySet<number>, lead: number | null) {
    if (lead === selectedId && ids.size === chosen.size && [...ids].every((id) => chosen.has(id))) return;
    chosen = ids;
    actionProblem = null;
    if (lead !== selectedId) {
      selectedId = lead;
      if (lead === null) selected = null;
      else loadSelected();
    }
    if (ids.size > 1) loadSelection();
    else selection = null;
  }

  function deselect() {
    choose(new Set(), null);
    anchor = null;
  }

  // pick selects from the list: one row, one more or less, or a range.
  async function pick(id: number, how: Pick) {
    if (how === "one" || chosen.size === 0) return select(id);
    if (how === "toggle") {
      const next = new Set(chosen);
      if (!next.delete(id)) next.add(id);
      anchor = id;
      choose(next, next.has(id) ? id : ([...next].at(-1) ?? null));
      return;
    }
    try {
      const all = (await list?.ids()) ?? [];
      const to = all.indexOf(id);
      const from = anchor === null ? -1 : all.indexOf(anchor);
      if (to < 0 || from < 0) return select(id);
      choose(new Set(all.slice(Math.min(from, to), Math.max(from, to) + 1)), id);
    } catch (e) {
      actionProblem = asProblem(e);
    }
  }

  async function selectAll() {
    try {
      const all = (await list?.ids()) ?? [];
      if (all.length === 0) return;
      const lead = selectedId !== null && all.includes(selectedId) ? selectedId : all[0];
      anchor = all[0];
      choose(new Set(all), lead);
    } catch (e) {
      actionProblem = asProblem(e);
    }
  }

  // Several selected repos are never left selected out of sight: a new Find
  // or filter keeps only the one the keyboard is on.
  $effect(() => {
    void query;
    untrack(() => {
      if (many && selectedId !== null) select(selectedId);
    });
  });

  // loadSelection sums up the selected repos, one request at a time.
  let summing = false;
  let sumAgain = false;
  async function loadSelection() {
    if (summing) {
      sumAgain = true;
      return;
    }
    summing = true;
    do {
      sumAgain = false;
      const ids = chosen;
      try {
        const s = await VS.Selection([...ids]);
        if (ids !== chosen) continue;
        if (s.missing.length === 0) {
          selection = s;
          continue;
        }
        // Some left the library: they're no longer selected.
        const left = new Set([...ids].filter((id) => !s.missing.includes(id)));
        choose(left, selectedId !== null && left.has(selectedId) ? selectedId : ([...left][0] ?? null));
      } catch {
        // The next change event tries again.
      }
    } while (sumAgain);
    summing = false;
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

  async function act(fn: () => Promise<void>): Promise<boolean> {
    actionProblem = null;
    try {
      await fn();
      return true;
    } catch (e) {
      actionProblem = asProblem(e);
      return false;
    }
  }

  // Return can come before the selected repo's details have loaded (right
  // after the first-run hint selects it), so wait for them, not drop it.
  async function open() {
    const id = selectedId;
    if (id === null || many) return;
    if (selected?.id !== id) await loadSelected();
    if (openers.length === 0) openers = await VS.Openers().catch(() => []);
    const opener = openers[0];
    if (id !== selectedId || selected?.id !== id || !selected.path || !opener) return;
    if (hintFor === id) hintFor = null;
    if (await act(() => VS.Open(id, opener.id))) noteCode();
  }

  // The app Open uses is the first one. It changes with the settings.
  const loadOpeners = () =>
    VS.Openers()
      .then((o) => (openers = o))
      .catch(() => {});

  // noteCode says, on the first Open ever, what a repo is. It stays until
  // it's dismissed: the app that just opened covers this window.
  function noteCode() {
    if (codeNoteSeen) return;
    codeNoteSeen = true;
    VS.UpdateSettings({ codeNoteSeen: true }).catch(() => {});
    say("Repos are other people's code. Look before you build or run anything in one.", undefined, true);
  }

  // exportActivity saves everything in Activity as a spreadsheet file.
  function exportActivity() {
    act(async () => {
      const entries: ActivityEntry[] = [];
      for (let next = 0; ; ) {
        const page = await VS.Activity(next);
        entries.push(...page.entries);
        next = page.next;
        if (!next) break;
      }
      if (await VS.SaveActivity(activityCSV(entries))) say(`Exported ${plural(entries.length, "line", "lines")} of Activity.`);
    });
  }

  // one runs a command that's for a single repo.
  function one(fn: (id: number) => Promise<void>) {
    const id = selectedId;
    if (id !== null && !many) act(() => fn(id));
  }

  // A preserved version opens like the repo does, in a folder of its own.
  async function openVersion(id: number, version: number) {
    if (openers.length === 0) openers = await VS.Openers().catch(() => []);
    await act(() => VS.OpenPreserved(id, version, openers[0]?.id ?? "system"));
  }

  async function closeVersion(id: number, version: number, confirmed = false) {
    actionProblem = null;
    try {
      await VS.ClosePreserved(id, version, confirmed);
    } catch (e) {
      const p = asProblem(e);
      if (p.code === "version.edited") {
        asking = { sentence: p.sentence, confirm: "Close and delete", run: () => closeVersion(id, version, true) };
      } else {
        actionProblem = p;
      }
    }
  }

  // addSubmodules opens Add with the repos a repo uses filled in.
  function addSubmodules(id: number) {
    act(async () => {
      const m = await VS.Submodules(id);
      if (m.repos.length === 0) {
        say("Its submodules aren't on GitHub, so StarVault can't add them.");
        return;
      }
      addText = m.repos.join("\n");
      adding = "repos";
      if (m.elsewhere > 0) say(`${plural(m.elsewhere, "submodule isn't", "submodules aren't")} on GitHub, so StarVault can't add ${m.elsewhere === 1 ? "it" : "them"}.`);
    });
  }

  // bulk runs a command on several repos and says so while it runs.
  async function bulk(doing: string, fn: () => Promise<void>) {
    busy = doing;
    await act(fn);
    busy = "";
  }

  // copy puts the selected repos' folders or GitHub addresses on the
  // clipboard, one a line.
  function copy(what: "paths" | "urls") {
    if (chosen.size === 0) return;
    act(async () => {
      const lines = (await VS.Links([...chosen]))[what];
      if (lines.length === 0) {
        say(chosen.size === 1 ? "That repo isn't downloaded yet, so it has no folder." : "None of those repos are downloaded yet.");
        return;
      }
      const text = lines.join("\n");
      try {
        await Clipboard.SetText(text);
      } catch {
        await navigator.clipboard?.writeText(text);
      }
      const names = what === "paths" ? ["path", "paths"] : ["GitHub URL", "GitHub URLs"];
      say(lines.length === 1 ? `Copied ${lines[0]}.` : `Copied ${plural(lines.length, names[0], names[1])}.`);
    });
  }

  // remove moves repos to Removed. A repo that may be the only copy asks
  // first; the others don't, because Undo brings them back.
  async function remove(ids: number[], confirmed = false) {
    actionProblem = null;
    // The selection moves to the next repo, as in a file manager.
    const next = selectedId !== null && ids.includes(selectedId) ? (list?.neighbour(selectedId, new Set(ids)) ?? null) : null;
    if (ids.length > 1) busy = `Removing ${count(ids.length)} repos…`;
    try {
      const res = await VS.Remove(ids, confirmed);
      if (res.removed.length === 0) {
        say(ids.length === 1 ? "That repo is no longer in your library." : "Those repos are no longer in your library.");
        return;
      }
      if (selectedId !== null && res.removed.includes(selectedId)) {
        if (next !== null && !res.removed.includes(next)) select(next);
        else deselect();
      }
      const text = res.removed.length === 1 ? `Removed ${res.names[0]}.` : `Removed ${plural(res.removed.length, "repo", "repos")}.`;
      say(text, async () => {
        await VS.Restore(res.removed);
        choose(new Set(res.removed), res.removed[0]);
        anchor = res.removed[0];
      });
      if (res.problem) actionProblem = res.problem;
      tick().then(() => list?.focus());
    } catch (e) {
      const p = asProblem(e);
      if (p.code === "repo.irreplaceable") {
        asking = { sentence: p.sentence, confirm: "Remove", run: () => remove(ids, true) };
      } else {
        actionProblem = p;
      }
    } finally {
      busy = "";
    }
  }

  // say shows a notice at the bottom of the window.
  function say(text: string, undo?: () => Promise<void>, stay = false) {
    notice = { text, undo };
    clearTimeout(noticeTimer);
    if (!stay) noticeTimer = setTimeout(() => (notice = null), 10_000);
  }

  function undo() {
    const back = notice?.undo;
    notice = null;
    clearTimeout(noticeTimer);
    if (back) act(back);
  }

  // askStop asks what happens to a profile's repos before it's no longer
  // followed (story 1.4). Keeping them is the default.
  function askStop(src: Source) {
    act(async () => {
      const p = await VS.PreviewStop(src.id);
      const waiting = p.pending > 0 ? ` ${plural(p.pending, "repo that isn't downloaded yet leaves", "repos that aren't downloaded yet leave")} the library.` : "";
      if (p.kept === 0) {
        asking = {
          sentence: `Stop following @${p.login}?${waiting}`,
          confirm: "Stop following",
          destructive: false,
          run: () => stop(src, true),
        };
        return;
      }
      asking = {
        sentence:
          `Stop following @${p.login}? Keep the ${p.kept === 1 ? "repo" : `${count(p.kept)} repos`} (${bytes(p.keptBytes)}) that ${p.kept === 1 ? "comes" : "come"} only from this profile, or remove ${p.kept === 1 ? "it" : "them"}?` +
          waiting,
        confirm: p.kept === 1 ? "Keep it" : "Keep them",
        destructive: false,
        run: () => stop(src, true),
        other: { label: p.kept === 1 ? "Remove it" : "Remove them", run: () => stop(src, false) },
      };
    });
  }

  async function stop(src: Source, keep: boolean, confirmed = false) {
    actionProblem = null;
    try {
      const res = await VS.RemoveSource(src.id, keep, confirmed);
      if (filter === `from:@${src.login}`) setFilter("");
      const n = res.removed.length;
      if (selectedId !== null && res.removed.includes(selectedId)) deselect();
      say(`Stopped following @${src.login}${n > 0 ? ` and removed ${plural(n, "repo", "repos")}` : ""}.`, async () => {
        if (n > 0) await VS.Restore(res.removed);
        await VS.AddSource(src.login);
      });
      if (res.problem) actionProblem = res.problem;
    } catch (e) {
      const p = asProblem(e);
      if (p.code === "repo.irreplaceable") {
        asking = { sentence: p.sentence, confirm: "Remove", run: () => stop(src, false, true) };
      } else {
        actionProblem = p;
      }
    }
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

  const SELECTION = new Set([
    "open",
    "reveal",
    "openTerminal",
    "openOnGitHub",
    "readme",
    "copyPath",
    "copyURL",
    "allowFull",
    "allowCurrent",
    "updateSelected",
    "removeSelected",
  ]);

  // command runs a menu command (shell:command) or its shortcut.
  function command(name: string) {
    const el = document.activeElement as HTMLElement | null;
    const typing = !!el?.closest("input, textarea, [contenteditable]");
    const inDialog = settingsOpen || !!asking || !!adding;
    // These are about the selected repos, so only with the list in sight.
    if (SELECTION.has(name) && (inDialog || view !== "library")) return;
    switch (name) {
      case "open":
        open();
        return;
      case "reveal":
        one(VS.Reveal);
        return;
      case "openTerminal":
        one(VS.OpenTerminal);
        return;
      case "openOnGitHub":
        one(VS.OpenOnGitHub);
        return;
      case "readme":
        if (reading || (!many && selected?.path && selected.updatedAt)) reading = !reading;
        tick().then(() => list?.focus());
        return;
      case "copyPath":
        copy("paths");
        return;
      case "copyURL":
        copy("urls");
        return;
      case "allowFull":
      case "allowCurrent": {
        const ids = [...chosen];
        const h = name === "allowFull" ? History.HistoryFull : History.HistoryCurrent;
        if (ids.length) act(() => VS.Allow(ids, h));
        return;
      }
      case "selectAll":
        // In a text field it's the text.
        if (el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement) el.select();
        else if (!inDialog && view === "library") selectAll();
        return;
      case "settings":
        settingsOpen = true;
        return;
      case "activity":
      case "removed":
        view = view === name ? "library" : name;
        if (view === "library") tick().then(() => list?.focus());
        return;
      case "removeSelected":
        // Not while typing: there ⌘⌫ deletes text.
        if (!typing && !busy && chosen.size > 0) remove([...chosen]);
        return;
      case "updateSelected": {
        const ids = [...chosen];
        if (ids.length) act(() => VS.UpdateNow(ids));
        return;
      }
      case "updateAll":
        act(() => VS.UpdateNow([]));
        return;
      case "addProfile":
        if (!settingsOpen && !asking && !adding) adding = "profile";
        return;
      case "addRepos":
        if (!settingsOpen && !asking && !adding) {
          addText = "";
          adding = "repos";
        }
        return;
      case "verifyVault":
        act(() => VS.VerifyVault());
        return;
      case "exportActivity":
        if (!inDialog) exportActivity();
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
    else if (a.token) adding = "token";
    else if (a.largest) {
      setFilter("");
      sort = Sort.SortSize;
    } else if (a.emptyRemoved) emptyRemoved();
    else if (a.cancelMove) act(() => VS.CancelMove());
    else if (a.filter) setFilter(a.filter);
  }

  function pause(choice: PauseChoice) {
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

  // Links dropped anywhere on the window open Add repos, filled in.
  let mayDrop = $derived(!settingsOpen && !asking && (adding === "" || adding === "repos") && !summary?.mode);

  function ondragover(e: DragEvent) {
    if (!mayDrop || !takesDrop(e.dataTransfer)) return;
    if (adding === "repos" && (e.target as Element | null)?.closest("textarea")) return; // the field takes it
    e.preventDefault();
    e.dataTransfer!.dropEffect = "copy";
    dropping = true;
  }

  function ondrop(e: DragEvent) {
    dropping = false;
    if (!mayDrop || (adding === "repos" && (e.target as Element | null)?.closest("textarea"))) return;
    const text = droppedText(e.dataTransfer);
    if (!text) return;
    e.preventDefault();
    addText = adding === "repos" && addText.trim() ? `${addText.trimEnd()}\n${text}` : text;
    adding = "repos";
  }

  function added(res: AddResult) {
    const ids = [...res.added, ...res.restored];
    if (ids.length === 0) return;
    setFilter("from:added");
    find = "";
    select(ids[0]);
    say(
      `Added ${plural(ids.length, "repo", "repos")} to your vault.` +
        (res.problems.length ? ` ${plural(res.problems.length, "couldn't be added", "couldn't be added")}.` : ""),
    );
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
    // AltGr types letters on some keyboards, and arrives as Ctrl and Alt.
    if (hasMod(e) && e.altKey && !e.getModifierState("AltGraph")) {
      const name = { KeyR: "reveal", KeyT: "openTerminal", KeyC: "copyPath" }[e.code];
      if (name) {
        e.preventDefault();
        command(name);
        return;
      }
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
            : k === "n"
              ? e.shiftKey
                ? "addProfile"
                : "addRepos"
              : k === ","
                ? "settings"
                : k === "c" && e.shiftKey
                  ? "copyURL"
                  : k === "a" && !inFind && !inOtherField
                    ? "selectAll"
                    : e.key === "Backspace" && !inFind && !inOtherField
                      ? "removeSelected"
                      : "";
      if (name) {
        e.preventDefault();
        command(name);
        return;
      }
    }
    if (settingsOpen || asking || adding) return;
    if (view !== "library") return;
    if (inOtherField) return;
    switch (e.key) {
      case "ArrowDown":
      case "ArrowUp":
        if (onButton && !inFind) return;
        if (inFind && e.shiftKey) return; // selects the text
        e.preventDefault();
        list?.move(e.key === "ArrowDown" ? 1 : -1, e.shiftKey);
        return;
      case "PageDown":
      case "PageUp":
        if (inFind) return;
        e.preventDefault();
        list?.move((e.key === "PageDown" ? 1 : -1) * (list?.pageRows() ?? 10), e.shiftKey);
        return;
      case "Home":
      case "End":
        if (inFind || onButton) return;
        e.preventDefault();
        list?.moveTo(e.key === "Home" ? 0 : Number.MAX_SAFE_INTEGER, e.shiftKey);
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
        } else if (reading) {
          reading = false;
        } else if (many && selectedId !== null) {
          select(selectedId);
        }
        return;
    }
    if (e.key === " " && !inFind && !onButton && !hasMod(e)) {
      e.preventDefault();
      command("readme");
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
  let sources = $derived(summary?.vault.sources ?? vault.sources);
  let profiles = $derived(sources.filter((s) => s.kind === SourceKind.SourceStars));
  let tokenSays = $derived(summary ? tokenNotice(summary) : null);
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
    return profiles.length === 1
      ? `@${profiles[0].login} hasn't starred anything yet. Star a repo on GitHub and it will appear here within the hour.`
      : "No repos yet.";
  });
</script>

<svelte:window
  {onkeydown}
  {ondragover}
  {ondrop}
  ondragleave={(e) => {
    if (!e.relatedTarget) dropping = false;
  }}
  ondragend={() => (dropping = false)}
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
    <div class="flex w-[188px] justify-end">
      <MenuButton
        class="hover:bg-accent rounded-md border px-2.5 py-1 disabled:opacity-50"
        items={[
          { label: "GitHub profile…", keys: `${keys.shift}${keys.mod}N`, run: () => command("addProfile") },
          { label: "Repos…", keys: `${keys.mod}N`, run: () => command("addRepos") },
        ]}
        >Add <span aria-hidden="true">▾</span></MenuButton
      >
    </div>
  </header>

  <div>
    {#if tokenSays && summary}
      {@const kind = summary.token.notice}
      <div class="bg-banner flex items-center gap-3 border-b px-4 py-2" role="status">
        <p class="m-0 flex-1">{tokenSays.text}</p>
        <Button
          size="sm"
          variant="ghost"
          onclick={() => {
            VS.DismissTokenNotice(kind);
            adding = "token";
          }}>{tokenSays.button}</Button
        >
        <Button size="sm" variant="ghost" onclick={() => VS.DismissTokenNotice(kind)}>{kind === "offer" ? "Not now" : "OK"}</Button>
      </div>
    {/if}
    {#if showBanner && counts}
      <div class="bg-banner flex items-center gap-3 border-b px-4 py-2">
        <p class="m-0 flex-1">
          {plural(counts.currentOnly, "large repo is", "large repos are")} kept as current version only (today's files, without
          past commits), to save about {bytes(counts.currentOnlySavedBytes)}. {counts.currentOnly === 1 ? "It's" : "They're"} kept if deleted
          from GitHub, but not if {counts.currentOnly === 1 ? "its" : "their"} history is rewritten.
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

  <div class="relative grid min-h-0 grid-cols-[200px_minmax(0,1fr)_320px]">
    <Sidebar
      {counts}
      {sources}
      problems={summary?.sourceProblems ?? {}}
      {filter}
      readOnly={!!summary?.mode}
      onfilter={setFilter}
      onstop={askStop}
    />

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
        {chosen}
        {columns}
        {progress}
        onselect={pick}
        oncolumns={(ids) => {
          columns = ids;
          saveColumns(ids);
        }}
        onopen={open}
        onsort={(s) => (sort = s)}
        onpage={(t, n, rev) => {
          total = t;
          notes = n;
          if (!hintDone && hintRevision !== null && rev >= hintRevision) showHint();
        }}
      />
      {#if emptyText}
        <div class="text-muted-foreground pointer-events-none absolute inset-x-0 top-16 px-8 text-center">
          <p class="m-0">{emptyText}</p>
          {#if !find.trim() && !filter && !listing}
            <button type="button" class="text-link pointer-events-auto mt-2 hover:underline" onclick={() => command("addRepos")}>Add repos…</button>
          {/if}
        </div>
      {/if}
    </section>

    <aside class="bg-pane min-h-0 overflow-y-auto border-l {view !== 'library' ? 'hidden' : ''}" aria-label="Details">
      {#if many && selection}
        <BulkDetail
          {selection}
          {busy}
          free={summary?.disk.free ?? 0}
          readOnly={!!summary?.mode}
          problem={actionProblem}
          onupdate={() => command("updateSelected")}
          onallow={(ids, h) => bulk("Starting the downloads…", () => VS.Allow(ids, h))}
          oncontinue={(ids) => bulk("Resuming updates…", () => VS.Allow(ids, History.HistoryFull))}
          onfullhistory={(ids) => bulk("Asking for their full history…", () => VS.GetFullHistory(ids))}
          onremove={() => command("removeSelected")}
        />
      {:else if selected}
        <RepoDetail
          repo={selected}
          progress={progress.get(selected.id)}
          {editor}
          {fileManager}
          hint={hintFor === selected.id}
          problem={actionProblem}
          onopen={open}
          onreveal={() => command("reveal")}
          ongithub={() => command("openOnGitHub")}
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
          onopenversion={(version) => openVersion(selected!.id, version)}
          oncloseversion={(version) => closeVersion(selected!.id, version)}
          onsubmodules={() => addSubmodules(selected!.id)}
          onreadme={() => command("readme")}
          onrestore={() => {
            const id = selected!.id;
            act(() => VS.Restore([id]));
          }}
        />
      {:else}
        <p class="text-muted-foreground m-0 p-4">Select a repo to see it here.</p>
      {/if}
    </aside>
    {#if reading && view === "library" && !many && selected}
      {@const r = selected}
      <div class="bg-background absolute inset-y-0 right-0 left-[200px] z-20 border-l">
        {#if r.path && r.updatedAt}
          <Readme large id={r.id} name={r.fullName} updatedAt={r.updatedAt} ontoggle={() => command("readme")} />
        {:else}
          <p class="text-muted-foreground m-0 p-4">{r.fullName} isn't downloaded yet, so there's no README to show.</p>
        {/if}
      </div>
    {/if}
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
      {#if notice.undo}
        <button type="button" class="text-link shrink-0 hover:underline" onclick={undo}>Undo</button>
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
    {#if !paused}
      <MenuButton
        side="above"
        class="shrink-0 hover:underline"
        items={[
          { label: "For 1 hour", run: () => pause(PauseChoice.PauseHour) },
          { label: "Until tomorrow", run: () => pause(PauseChoice.PauseTomorrow) },
          { label: "Until I resume", run: () => pause(PauseChoice.PauseResumed) },
        ]}>Pause updates</MenuButton
      >
    {/if}
  </footer>
</div>

{#if settingsOpen}
  <SettingsDialog
    onclose={() => {
      settingsOpen = false;
      loadOpeners();
    }}
    {onreopen}
    onrebuild={() => {
      settingsOpen = false;
      askRebuild();
    }}
  />
{/if}
{#if adding === "profile"}
  <AddProfile
    free={Math.max(0, (summary?.disk.free ?? 0) - (summary?.disk.margin ?? 0))}
    followed={profiles.map((s) => s.login)}
    onadded={(login) => {
      setFilter("");
      say(`Keeping the stars of @${login}.`);
    }}
    onclose={() => (adding = "")}
  />
{/if}
{#if adding === "repos"}
  <AddRepos
    bind:text={addText}
    free={Math.max(0, (summary?.disk.free ?? 0) - (summary?.disk.margin ?? 0))}
    onadded={added}
    onclose={() => (adding = "")}
  />
{/if}
{#if adding === "token"}
  <TokenSheet onclose={() => (adding = "")} />
{/if}
{#if dropping && adding !== "repos"}
  <div class="border-link bg-background/80 pointer-events-none fixed inset-2 z-50 grid place-items-center rounded-xl border-2 border-dashed" aria-hidden="true">
    <p class="m-0 text-[15px] font-medium">Drop to add it to your vault</p>
  </div>
{/if}
{#if asking}
  {@const a = asking}
  <Confirm
    sentence={a.sentence}
    confirm={a.confirm}
    destructive={a.destructive ?? true}
    other={a.other}
    onconfirm={a.run}
    onclose={() => {
      if (asking === a) asking = null;
    }}
  />
{/if}

// Status words, glyphs and sentences. The words are fixed and identical
// everywhere (glossary, system design §2); colour never carries meaning alone.
import { Status, History, Hold } from "$bindings/starvault/core/domain/models";
import type { RepoView, Progress } from "$bindings/starvault/core/vault/models";
import { bytes, date, plural, relTime, when } from "./format";
import { goneWhy } from "./activity";

export const STATUS: Record<string, { glyph: string; word: string; cls: string; filter: string }> = {
  [Status.StatusSafe]: { glyph: "✓", word: "Safe", cls: "text-safe", filter: "is:safe" },
  [Status.StatusUpdating]: { glyph: "↻", word: "Updating", cls: "text-updating", filter: "is:updating" },
  [Status.StatusNeedsOK]: { glyph: "◇", word: "Needs your OK", cls: "text-needs-ok", filter: "is:needs-ok" },
  [Status.StatusCantUpdate]: { glyph: "!", word: "Can't update", cls: "text-cant-update", filter: "is:cant-update" },
  [Status.StatusGone]: { glyph: "⌂", word: "Gone from GitHub", cls: "text-gone", filter: "is:gone" },
};

/** Statuses that get a sidebar filter when some repos have them. */
export const ATTENTION = [Status.StatusGone, Status.StatusNeedsOK, Status.StatusCantUpdate];

/** The filter for repos that left every source. */
export const UNSTARRED = { glyph: "☆", word: "No longer starred", filter: "is:unstarred" };

/** The filter for repos only profiles no longer followed list. */
export const UNFOLLOWED = { glyph: "○", word: "No longer followed", filter: "is:unfollowed" };

/** sourceNames says where a repo comes from: "@maya-dev, Added by you" or
 * "@sam-ops, no longer followed". */
export function sourceNames(sources: string[]): string {
  return sources
    .map((s) => {
      if (s === "added") return "Added by you";
      const stopped = s.startsWith("stopped:");
      return `@${s.replace(/^(stars|stopped):/, "")}${stopped ? ", no longer followed" : ""}`;
    })
    .join("; ");
}

export const CURRENT_ONLY =
  "Current version only: you have today's files. Earlier versions, and protection if GitHub's history is rewritten, need full history.";

/** sentence is the detail pane's one-sentence explanation of a repo. free
 * is the vault disk's free space, for a held repo's figures. */
export function sentence(r: RepoView, p: Progress | undefined, now: number, free = 0): string {
  switch (r.status) {
    case Status.StatusSafe:
      if (r.downloading && r.operation === "upgrade") {
        const pct = p && p.percent > 0 ? `, ${Math.round(p.percent)}%` : "";
        return `Getting full history${pct}. Until it finishes, you have the current version only.`;
      }
      if (r.downloading && r.operation === "update") return `Checking for updates. Last updated ${relTime(r.updatedAt, now)}.`;
      if (r.upgradeRequested) return `Updated ${relTime(r.updatedAt, now)}. Getting its full history is next.`;
      if (r.history === History.HistoryCurrent) return `Updated ${relTime(r.updatedAt, now)}. ${CURRENT_ONLY}`;
      return `Updated ${relTime(r.updatedAt, now)}, with full history.`;
    case Status.StatusUpdating:
      if (r.downloading) {
        const pct = p && p.percent > 0 ? `, ${Math.round(p.percent)}%` : "";
        if (r.allowed) {
          const how = r.allowed === History.HistoryCurrent ? "the current version only" : "full history";
          return `Downloading ${how}${pct}. Cancelling discards what's downloaded so far.`;
        }
        return `Downloading for the first time${pct}.`;
      }
      if (r.problemSentence) return `${r.problemSentence} StarVault tries again ${when(r.nextAttemptAt, now)}.`;
      return "Waiting its turn. Smaller repos download first, so most of your stars are safe quickly.";
    case Status.StatusNeedsOK:
      if (r.hold === Hold.HoldDisk) {
        return "There isn't room for it yet. StarVault keeps space free for your computer, and downloads it when there's room.";
      }
      if (r.hold === Hold.HoldRunaway) {
        return "Its history keeps being rewritten on GitHub, and keeping every version was filling your disk, so updates are held. Everything preserved so far is kept. Letting it continue starts a new day's allowance.";
      }
      const room = free > 0 ? ` You have ${bytes(free)} free.` : "";
      if (r.hold === Hold.HoldOversized) {
        return `Much larger than GitHub reported: its files alone are about ${bytes(r.heldBytes)}, so StarVault waits for your OK.${room}`;
      }
      if (r.hold === Hold.HoldSpaceLimit) {
        return `It would take your vault past its space limit, so it waits for your OK. About ${bytes(r.estimates.fullBytes)} with full history.${room}`;
      }
      return `About ${bytes(r.estimates.fullBytes)} with full history.${room}`;
    case Status.StatusCantUpdate:
      if (r.damaged > 0) {
        return `${damagedFiles(r.damaged)} in this repo's history ${r.damaged === 1 ? "is" : "are"} damaged on disk, and GitHub couldn't replace ${r.damaged === 1 ? "it" : "them"}. The rest is kept${r.problemCode ? "" : ", and updates continue"}.`;
      }
      return `Since ${date(r.problemSince, now)}: ${r.problemSentence || "the download keeps failing."} StarVault tries again ${when(r.nextAttemptAt, now)}.`;
    case Status.StatusGone: {
      const why = goneWhy(r.goneReason);
      const since = r.goneAt ? ` on ${date(r.goneAt, now)}` : "";
      if (r.damaged > 0) {
        return `${why || "Deleted on GitHub or made private"}${since}. ${damagedFiles(r.damaged)} in your copy's history ${r.damaged === 1 ? "is" : "are"} damaged on disk; the rest is kept.`;
      }
      return why ? `${why}${since}. Your copy is safe.` : `Deleted on GitHub or made private${since}. Your copy is safe.`;
    }
    default:
      return "";
  }
}

const damagedFiles = (n: number) => plural(n, "file", "files");

/**
 * clauses are the facts Safe doesn't cover (system design §2): the folder,
 * a rename, no longer starred, Git LFS. Each is one sentence, with the
 * action that resolves it, if there is one.
 */
export type Clause = { text: string; action?: "switch" | "move" | "changes" | "submodules" };

export function clauses(r: RepoView, now: number): Clause[] {
  const out: Clause[] = [];
  const from = r.folderAt ? ` from ${date(r.folderAt, now)}` : "";
  switch (r.folderState) {
    case "rewritten":
      out.push({
        text: `Your folder shows the version${from}. History was rewritten on GitHub ${relTime(r.rewrittenAt, now)}, and that version is preserved.`,
        action: "switch",
      });
      break;
    case "yourChanges":
      out.push({ text: `Your folder shows the version${from} and has changes of yours, so StarVault leaves it as it is. Updates are still kept.`, action: "changes" });
      break;
    case "otherBranch":
      out.push({ text: "Your folder is on another branch, so StarVault leaves it as it is. Updates are still kept.", action: "changes" });
      break;
    case "updatesOff":
      out.push({ text: `Your folder shows the version${from}. Working folders aren't updated, as set in Settings. Updates are still kept.` });
      break;
  }
  if (r.previousName) out.push({ text: `Now called ${r.fullName}. Its folder still has the old name.`, action: "move" });
  if (r.unstarred) out.push({ text: "No longer starred. It's kept." });
  if (r.unfollowed) out.push({ text: "You no longer follow the profile it came from. It's kept, and still updates." });
  if (r.submodules > 0) {
    out.push({ text: r.submodules === 1 ? "Uses a submodule: another repo, which isn't downloaded with it." : `Uses ${r.submodules} submodules: other repos, which aren't downloaded with it.`, action: "submodules" });
  }
  if (r.lfs) out.push({ text: "Large files stored with Git LFS aren't kept, only their pointers." });
  return out;
}

/** PRESERVED says what each kind of preserved version is. */
export const PRESERVED: Record<string, string> = {
  rewritten: "Before history was rewritten",
  deletedRef: "Deleted on GitHub",
  movedTag: "Before the tag moved",
  repoGone: "When it went from GitHub",
};

/** refName shows a ref the way people say it: main, v1.2 (tag). */
export function refName(ref: string): string {
  if (ref.startsWith("refs/heads/")) return ref.slice(11);
  if (ref.startsWith("refs/tags/")) return `${ref.slice(10)} (tag)`;
  return ref;
}

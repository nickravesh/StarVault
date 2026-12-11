// Status words, glyphs and sentences. The words are fixed and identical
// everywhere (glossary, system design §2); colour never carries meaning alone.
import { Status, History, Hold } from "$bindings/starvault/core/domain/models";
import type { RepoView, Progress } from "$bindings/starvault/core/vault/models";
import { bytes, date, relTime, when } from "./format";

export const STATUS: Record<string, { glyph: string; word: string; cls: string; filter: string }> = {
  [Status.StatusSafe]: { glyph: "✓", word: "Safe", cls: "text-safe", filter: "is:safe" },
  [Status.StatusUpdating]: { glyph: "↻", word: "Updating", cls: "text-updating", filter: "is:updating" },
  [Status.StatusNeedsOK]: { glyph: "◇", word: "Needs your OK", cls: "text-needs-ok", filter: "is:needs-ok" },
  [Status.StatusCantUpdate]: { glyph: "!", word: "Can't update", cls: "text-cant-update", filter: "is:cant-update" },
  [Status.StatusGone]: { glyph: "⌂", word: "Gone from GitHub", cls: "text-gone", filter: "is:gone" },
};

/** Statuses that get a sidebar filter when some repos have them. */
export const ATTENTION = [Status.StatusGone, Status.StatusNeedsOK, Status.StatusCantUpdate];

export const CURRENT_ONLY =
  "Current version only: you have today's files. Earlier versions, and protection if GitHub's history is rewritten, need full history.";

/** sentence is the detail pane's one-sentence explanation of a repo. */
export function sentence(r: RepoView, p: Progress | undefined, now: number): string {
  switch (r.status) {
    case Status.StatusSafe:
      if (r.history === History.HistoryCurrent) return `Updated ${relTime(r.updatedAt, now)}. ${CURRENT_ONLY}`;
      return `Updated ${relTime(r.updatedAt, now)}, with full history.`;
    case Status.StatusUpdating:
      if (r.downloading) {
        const pct = p && p.percent > 0 ? `, ${Math.round(p.percent)}%` : "";
        return `Downloading for the first time${pct}.`;
      }
      if (r.problemSentence) return `${r.problemSentence} StarVault tries again ${when(r.nextAttemptAt, now)}.`;
      return "Waiting its turn. Smaller repos download first, so most of your stars are safe quickly.";
    case Status.StatusNeedsOK:
      if (r.hold === Hold.HoldDisk) {
        return "There isn't room for it yet. StarVault keeps space free for your computer, and downloads it when there's room.";
      }
      return `It's about ${bytes(r.sizeBytes)}, so StarVault waits for your OK before downloading it. Allowing large downloads comes in a later version.`;
    case Status.StatusCantUpdate:
      return `Since ${date(r.problemSince, now)}: ${r.problemSentence || "the download keeps failing."} StarVault tries again ${when(r.nextAttemptAt, now)}.`;
    case Status.StatusGone:
      return "It's gone from GitHub. Your copy is safe.";
    default:
      return "";
  }
}

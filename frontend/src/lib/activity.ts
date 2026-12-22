// Activity sentences (spec §2): one plain line per event, grouped by day.
// The Go side stores a kind and a little data; the words live here.
import type { ActivityEntry } from "$bindings/starvault/core/index/models";
import { bytes, count, date, parseTime, plural } from "./format";

export type Line = {
  id: number;
  at: Date;
  /** text before the repo name, the repo name (a link), and text after. */
  before: string;
  repo?: { id: number; name: string };
  after: string;
};

const num = (v: unknown): number => (typeof v === "number" ? v : 0);
const str = (v: unknown): string => (typeof v === "string" ? v : "");

/** goneWhy is the sentence ending for why GitHub doesn't serve a repo. */
export function goneWhy(reason: string): string {
  switch (reason) {
    case "":
    case "deleted":
      return "";
    case "dmca":
      return "GitHub took it down after a DMCA notice";
    case "tos":
      return "GitHub disabled it";
    default:
      return "GitHub blocked it";
  }
}

/** line turns an Activity entry into words. */
export function line(e: ActivityEntry): Line {
  const at = parseTime(e.at) ?? new Date();
  const d = e.data ?? {};
  const repo = e.repoId ? { id: e.repoId, name: e.repoName || "A repo" } : undefined;
  const from = e.sourceLogin ? ` from @${e.sourceLogin}` : "";
  const l = (before: string, after = "", r = repo): Line => ({ id: e.id, at, before, repo: r, after });

  switch (e.kind) {
    case "vaultCreated":
      return l(`Started keeping the stars${from} in ${str(d.path)}`, "", undefined);
    case "listingComplete":
      return l(`Found all the stars${from}`, "", undefined);
    case "sourceAdded":
      return l(`Started keeping the stars${from}`, "", undefined);
    case "added":
      return num(d.count) > 1 ? l(`You added ${plural(num(d.count), "repo", "repos")}`, "", undefined) : l("You added");
    case "sourceStopped":
      return l(`Stopped following ${e.sourceLogin ? `@${e.sourceLogin}` : "a profile"}${d.kept ? ". The repos are kept." : ""}`, "", undefined);
    case "newStars":
      return l(`${plural(num(d.count), "new repo", "new repos")}${from}`, "", undefined);
    case "updated":
      return l(`${plural(num(d.count), "update", "updates")} downloaded`, "", undefined);
    case "preservedSide": {
      const n = num(d.count);
      return l("", `: ${n === 1 ? "a branch or tag was" : `${count(n)} branches or tags were`} deleted or moved on GitHub, previous versions preserved`);
    }
    case "rewritten":
      return l(
        "",
        d.folderKept
          ? ": history rewritten on GitHub, previous version preserved. Your folder still shows the earlier version."
          : ": history rewritten on GitHub, previous version preserved",
      );
    case "gone": {
      const why = goneWhy(str(d.reason));
      return l("", why ? ` is gone from GitHub: ${why}. Your copy is kept.` : " is gone from GitHub. Your copy is kept.");
    }
    case "back":
      return l("", " is back on GitHub");
    case "unstarred":
      return l("", ` is no longer starred${from}. It's kept.`);
    case "renamed":
      return l(`${str(d.from)} is now called `, "");
    case "folderMoved":
      return l("Moved the folder of ", ` to ${str(d.to)}`);
    case "cantUpdate":
      return l("", ` hasn't updated for a day. ${str(d.sentence)}`.trimEnd());
    case "listingSuspect":
      return l(
        `GitHub's list of stars${from} was missing ${plural(num(d.absent), "repo", "repos")}, so StarVault changed nothing and will look again`,
        "",
        undefined,
      );
    case "pausedWhileQuit":
      return l("Updates were paused while StarVault was quit", "", undefined);
    case "runaway":
      return l("", `: history keeps being rewritten on GitHub (${bytes(num(d.bytes))} preserved today), so updates are held. Everything preserved so far is kept.`);
    case "allowed":
      if (d.continued) return l("Let ", " keep updating");
      return l("Allowed ", d.history === "current" ? " to download the current version only" : " to download with full history");
    case "removed":
      return l("Removed ", "");
    case "restored":
      return l("Restored ", d.downloads ? ", downloading it again" : "");
    case "deleted":
      return l("Deleted ", num(d.bytes) > 0 ? ` permanently, freeing ${bytes(num(d.bytes))}` : " permanently");
    case "trashed":
      return l("Moved ", " to the Trash after 30 days in Removed");
    case "folderFound":
      return l("", `: its folder moved to ${str(d.to)}`);
    case "folderMissing":
      return l("", "'s folder was deleted outside StarVault. It's in Removed; Restore downloads it again.");
    case "vaultOpened": {
      // A vault this computer's index didn't know: another computer's, or
      // after Rebuild index.
      const found = num(d.found);
      const machine = str(d.machine);
      const where = machine ? `Opened a vault last used on ${machine} on ${date(str(d.at), Date.now())}` : "Opened the vault";
      return l(found > 0 ? `${where}; found ${count(found)} ${plural(found, "repo", "repos")} in its folder` : where, "", undefined);
    }
    case "moveStarted":
      return l(`Started moving the vault to ${str(d.to)}`, "", undefined);
    case "vaultMoved":
      return l(`Moved the vault from ${str(d.from)} to ${str(d.to)}`, "", undefined);
    case "moveCancelled":
      return l(`Cancelled moving the vault to ${str(d.to)}; it stays where it was`, "", undefined);
    case "moveFailed":
      return l(`Couldn't move the vault to ${str(d.to)}; it stays where it was`, "", undefined);
    case "moveLeftovers": {
      const names = Array.isArray(d.names) ? d.names.map(str) : [];
      if (names.length > 0 || d.rest) {
        // It exists only there: never suggest deleting the folder.
        const what = names.length > 0 ? `: ${names.join(", ")}` : "";
        return l(`What changed while the vault was moving is still at ${str(d.from)}${what}`, "", undefined);
      }
      return l(`Some files at ${str(d.from)} couldn't be deleted after the move; you can delete that folder`, "", undefined);
    }
    case "damaged": {
      const n = num(d.count);
      return l("", `: ${plural(n, "file", "files")} in its history ${n === 1 ? "is" : "are"} damaged on disk, and GitHub couldn't replace ${n === 1 ? "it" : "them"}`);
    }
    case "repaired":
      return l("Repaired ", ": files damaged on disk were downloaded from GitHub again");
    case "verified": {
      const damaged = num(d.damaged);
      return l(`Verified ${plural(num(d.count), "repo", "repos")}: ${damaged > 0 ? `${count(damaged)} damaged` : "all intact"}`, "", undefined);
    }
    case "indexRebuilt":
      return l("Rebuilt the index from the vault folder", "", undefined);
    case "spaceLimit":
      return l(num(d.bytes) > 0 ? `Set the vault's space limit to ${bytes(num(d.bytes))}` : "Removed the vault's space limit", "", undefined);
    case "fullHistory":
      return l("Got the full history of ", "");
    case "oversized":
      return l("", ` is much larger than GitHub reported (${bytes(num(d.bytes))} of files), so it waits for your OK`);
    case "adopted":
      return l("Found an existing copy of ", ` in ${str(d.folder)}`);
    default:
      return l(e.kind, "");
  }
}

const dayFmt = new Intl.DateTimeFormat(undefined, { weekday: "long", day: "numeric", month: "long" });

/** dayLabel is the heading of a day's group: Today, Yesterday, or a date. */
export function dayLabel(d: Date, now: number): string {
  const start = new Date(now);
  start.setHours(0, 0, 0, 0);
  const t = d.getTime();
  if (t >= start.getTime()) return "Today";
  if (t >= start.getTime() - 86_400_000) return "Yesterday";
  return dayFmt.format(d);
}

/** groupByDay keeps the entries' order (newest first). */
export function groupByDay(lines: Line[], now: number): { day: string; lines: Line[] }[] {
  const out: { day: string; lines: Line[] }[] = [];
  for (const ln of lines) {
    const day = dayLabel(ln.at, now);
    const last = out[out.length - 1];
    if (last && last.day === day) last.lines.push(ln);
    else out.push({ day, lines: [ln] });
  }
  return out;
}

// A cell of a CSV file. A spreadsheet takes one that starts with =, +, -
// or @ for a formula, so those get an apostrophe in front.
function cell(s: string): string {
  const safe = /^[=+\-@\t\r]/.test(s) ? `'${s}` : s;
  return /[",\r\n]/.test(safe) ? `"${safe.replaceAll('"', '""')}"` : safe;
}

/** activityCSV is an export of Activity, in the order it's given. */
export function activityCSV(entries: ActivityEntry[]): string {
  const rows = entries.map((e) => {
    const l = line(e);
    const what = `${l.before}${l.repo ? `${l.before && !l.before.endsWith(" ") ? " " : ""}${l.repo.name}` : ""}${l.after}`;
    return [l.at.toISOString(), what.trim(), l.repo?.name ?? "", e.sourceLogin].map((c) => cell(c ?? "")).join(",");
  });
  // The mark at the start tells Excel the text is UTF-8.
  return `\uFEFF${["Time,What happened,Repo,Profile", ...rows].join("\r\n")}\r\n`;
}

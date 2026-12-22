// The summary line (spec §4): one sentence that changes with the situation.
import { Status } from "$bindings/starvault/core/domain/models";
import type { Summary } from "$bindings/starvault/core/vault/models";
import { bytes, count, date, duration, parseTime, plural, relTime } from "./format";

export type Action = {
  label: string;
  filter?: string;
  resume?: boolean;
  settings?: boolean;
  largest?: boolean;
  emptyRemoved?: boolean;
  cancelMove?: boolean;
  token?: boolean;
};
export type Line = { text: string; actions?: Action[] };

/** Sample is a moment's kept bytes, for estimating time left. */
export type Sample = { t: number; kept: number };

const clockFmt = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit" });
const dayClockFmt = new Intl.DateTimeFormat(undefined, { weekday: "short", hour: "2-digit", minute: "2-digit" });

/** pausedUntil says when a pause ends: "18:00", "Mon 09:00", or null if not paused. */
export function pausedUntil(s: Summary, now: number): string | null {
  const d = parseTime(s.pausedUntil);
  if (!d || d.getTime() <= now) return null;
  if (d.getFullYear() >= 9999) return "you resume";
  return d.getTime() - now > 20 * 3_600_000 ? dayClockFmt.format(d) : clockFmt.format(d);
}

export function summaryLine(s: Summary, samples: Sample[], now: number, firstRun = false): Line {
  const c = s.counts;
  const by = (st: Status) => c.byStatus[st] ?? 0;
  const needsOK = by(Status.StatusNeedsOK);
  const cant = by(Status.StatusCantUpdate);
  const listing = s.listings.find((l) => !l.done);
  const checked = c.lastCheckedAt ? relTime(c.lastCheckedAt, now) : "";

  // Move vault (spec §3.7) says how far it got.
  if (s.move) {
    if (s.move.finishing) return { text: `Finishing the move to ${s.move.dest}…` };
    const of = s.move.total > 0 ? ` ${count(s.move.done)} of ${count(s.move.total)}` : "";
    return { text: `Moving vault to ${s.move.dest}…${of}`, actions: [{ label: "Cancel", cancelMove: true }] };
  }
  // A read-only vault (system design §3.9, spec §4) says so first.
  if (s.mode === "missing") {
    return {
      text: s.drive
        ? `${s.drive} isn't connected. Updates resume when it is.`
        : `StarVault can't find your vault at ${s.vault.path}. Updates resume when it's back.`,
    };
  }
  if (s.mode === "lockedElsewhere") {
    return { text: `This vault is in use by StarVault on ${s.holder}. It opens here when that StarVault quits.` };
  }
  const paused = pausedUntil(s, now);
  if (paused) return { text: `Paused until ${paused}`, actions: [{ label: "Resume", resume: true }] };
  if (s.offline) {
    return { text: `Offline${checked ? ` · last checked ${checked}` : ""}. Updates resume when you're back online.` };
  }
  if (s.problem && s.problem.code === "vault.spaceLimit") {
    return { text: s.problem.sentence, actions: [{ label: "Change limit", settings: true }, { label: "Review", filter: "is:needs-ok" }] };
  }
  if (s.problem && s.problem.code === "disk.margin") {
    // The disk guard (spec §4): what frees room.
    const actions: Action[] = [{ label: "Show largest", largest: true }];
    if (s.counts.removedBytes > 0) actions.push({ label: `Empty removed (${bytes(s.counts.removedBytes)})`, emptyRemoved: true });
    actions.push({ label: "Move vault…", settings: true });
    return { text: s.problem.sentence, actions };
  }
  if (s.problem && s.problem.code !== "github.rateLimited") return { text: s.problem.sentence };

  const parts: string[] = [];
  if (listing && c.total === 0) {
    parts.push("Finding your stars…");
  } else if (c.total === 0) {
    return { text: "No repos yet" };
  } else if (listing) {
    parts.push(`Finding your stars… ${count(c.total)} so far`);
  }

  // Routine updates make kept repos Updating for a moment; only repos
  // with no copy yet make this a downloading line.
  const toDownload = c.toDownload;
  if (toDownload > 0) {
    parts.push(`${count(c.total - toDownload - needsOK - cant)} of ${count(c.total)} safe`);
    const downloading = s.active.length;
    if (downloading > 0) parts.push(`downloading ${count(Math.min(downloading, toDownload))}`);
    const left = timeLeft(samples, c.remainingBytes);
    if (left) parts.push(`${left} left`);
    if (firstRun) parts.push("You can close this window");
  } else if (s.catchingUp && !listing) {
    parts.push(`Catching up on changes since ${date(s.catchingUp.from, now)}`);
  } else if (!listing) {
    parts.push(plural(c.total, "repo", "repos"));
    parts.push(bytes(c.keptBytes));
    if (needsOK + cant === 0) parts.push("all safe");
    if (checked && !s.verifying) parts.push(`checked ${checked}`);
  }
  // Help → Verify Vault Now.
  if (s.verifying) parts.push(`verifying ${count(s.verifying.done)} of ${count(s.verifying.total)}`);
  if (s.problem) parts.push(s.problem.sentence);
  else if (s.fullPassHours > 1 && !listing) parts.push(`every star is checked within about ${s.fullPassHours} h`);

  if (needsOK + cant > 0 && toDownload === 0 && !listing) {
    parts.splice(2, 0, `all safe except ${count(needsOK + cant)}`);
    const filter = needsOK > 0 ? "is:needs-ok" : "is:cant-update";
    return { text: parts.join(" · "), actions: [{ label: "Review", filter }] };
  }
  // At GitHub's hourly limit without a token, one would help.
  if (s.problem?.code === "github.rateLimited" && s.token.status !== "ok") {
    return { text: parts.join(" · "), actions: [{ label: "Add a GitHub token", token: true }] };
  }
  return { text: parts.join(" · ") };
}

/** timeLeft estimates the time to download what's left from recent speed. */
function timeLeft(samples: Sample[], remaining: number): string | null {
  if (samples.length < 2 || remaining <= 0) return null;
  const a = samples[0];
  const b = samples[samples.length - 1];
  const secs = (b.t - a.t) / 1000;
  const rate = (b.kept - a.kept) / secs;
  if (secs < 10 || rate <= 0) return null;
  return duration(remaining / rate);
}

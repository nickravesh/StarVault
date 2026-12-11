// The summary line (spec §4): one sentence that changes with the situation.
import { Status } from "$bindings/starvault/core/domain/models";
import type { Summary } from "$bindings/starvault/core/vault/models";
import { bytes, count, duration, plural } from "./format";

export type Line = { text: string; action?: { label: string; filter: string } };

/** Sample is a moment's kept bytes, for estimating time left. */
export type Sample = { t: number; kept: number };

export function summaryLine(s: Summary, samples: Sample[]): Line {
  const c = s.counts;
  const by = (st: Status) => c.byStatus[st] ?? 0;
  const safe = by(Status.StatusSafe) + by(Status.StatusGone);
  const needsOK = by(Status.StatusNeedsOK);
  const cant = by(Status.StatusCantUpdate);
  const listing = s.listings.find((l) => !l.done);

  if (s.problem && s.problem.code !== "github.rateLimited") return { text: s.problem.sentence };

  const parts: string[] = [];
  if (listing && c.total === 0) {
    parts.push("Finding your stars…");
  } else if (c.total === 0) {
    return { text: "No repos yet" };
  } else if (listing) {
    parts.push(`Finding your stars… ${count(c.total)} so far`);
  }

  const downloading = s.active.length;
  const waiting = by(Status.StatusUpdating);
  if (waiting > 0 || downloading > 0) {
    parts.push(`${count(safe)} of ${count(c.total)} safe`);
    if (downloading > 0) parts.push(`downloading ${count(downloading)}`);
    const left = timeLeft(samples, c.remainingBytes);
    if (left) parts.push(`${left} left`);
  } else if (!listing) {
    parts.push(plural(c.total, "repo", "repos"));
    parts.push(bytes(c.keptBytes));
    if (needsOK + cant === 0) parts.push("all safe");
  }
  if (s.problem) parts.push(s.problem.sentence);

  if (needsOK + cant > 0 && waiting === 0 && downloading === 0 && !listing) {
    parts.push(`all safe except ${count(needsOK + cant)}`);
    const filter = needsOK > 0 ? "is:needs-ok" : "is:cant-update";
    return { text: parts.join(" · "), action: { label: "Review", filter } };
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

// Numbers and times in the voice of spec §9: plain, specific, no jargon.

const nf = new Intl.NumberFormat();

export function count(n: number): string {
  return nf.format(n);
}

export function plural(n: number, one: string, many: string): string {
  return `${count(n)} ${n === 1 ? one : many}`;
}

/** bytes formats a size the way Go's humanBytes does: "9.4 GB", "25 GB". */
export function bytes(n: number): string {
  if (n < 1000) return `${n} bytes`;
  const units = ["KB", "MB", "GB", "TB"];
  let f = n;
  let i = -1;
  while (f >= 1000 && i < units.length - 1) {
    f /= 1000;
    i++;
  }
  const v = f >= 10 ? String(Math.round(f)) : String(Math.round(f * 10) / 10);
  return `${v} ${units[i]}`;
}

/** parseTime reads a Go time; Go's zero time and empty strings are null. */
export function parseTime(iso?: string | null): Date | null {
  if (!iso) return null;
  const d = new Date(iso);
  if (Number.isNaN(d.getTime()) || d.getUTCFullYear() < 1971) return null;
  return d;
}

const clockFmt = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit" });
const dayFmt = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "short" });
const dayYearFmt = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "short", year: "numeric" });
const fullFmt = new Intl.DateTimeFormat(undefined, { dateStyle: "full", timeStyle: "short" });

const longFmt = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "long", year: "numeric" });

/** longDate writes a day out in full: "10 March 2027". */
export function longDate(d: Date): string {
  return longFmt.format(d);
}

function startOfDay(t: number): number {
  const d = new Date(t);
  d.setHours(0, 0, 0, 0);
  return d.getTime();
}

function day(d: Date, now: number): string {
  return d.getFullYear() === new Date(now).getFullYear() ? dayFmt.format(d) : dayYearFmt.format(d);
}

/** relTime says when something happened: "just now", "yesterday at 18:02". */
export function relTime(iso: string | null | undefined, now: number): string {
  const d = parseTime(iso);
  if (!d) return "—";
  const secs = Math.round((now - d.getTime()) / 1000);
  if (secs < 45) return "just now";
  const mins = Math.round(secs / 60);
  if (mins < 60) return `${mins} min ago`;
  const today = startOfDay(now);
  if (d.getTime() >= today) return `${Math.round(mins / 60)} h ago`;
  if (d.getTime() >= today - 86_400_000) return `yesterday at ${clockFmt.format(d)}`;
  const days = Math.round((today - startOfDay(d.getTime())) / 86_400_000);
  if (days < 7) return `${days} days ago`;
  return `on ${day(d, now)}`;
}

/** when says when something will happen: "at 14:05", "tomorrow at 09:00". */
export function when(iso: string | null | undefined, now: number): string {
  const d = parseTime(iso);
  if (!d || d.getTime() <= now + 30_000) return "shortly";
  const today = startOfDay(now);
  const t = d.getTime();
  if (t < today + 86_400_000) return `at ${clockFmt.format(d)}`;
  if (t < today + 2 * 86_400_000) return `tomorrow at ${clockFmt.format(d)}`;
  return `on ${day(d, now)} at ${clockFmt.format(d)}`;
}

/** date says which day: "3 Dec", or "3 Dec 2024" in another year. */
export function date(iso: string | null | undefined, now: number): string {
  const d = parseTime(iso);
  return d ? day(d, now) : "—";
}

/** exact is the full time, for tooltips. */
export function exact(iso: string | null | undefined): string {
  const d = parseTime(iso);
  return d ? fullFmt.format(d) : "";
}

/** duration says how long: "about 25 min", "about 2 h". */
export function duration(secs: number): string {
  if (secs < 60) return "less than a minute";
  const mins = Math.round(secs / 60);
  if (mins < 60) return `about ${mins} min`;
  const hours = Math.round(mins / 6) / 10;
  return `about ${hours >= 10 ? Math.round(hours) : hours} h`;
}

/** splitName splits "owner/repo". */
export function splitName(full: string): { owner: string; name: string } {
  const i = full.indexOf("/");
  return i < 0 ? { owner: "", name: full } : { owner: full.slice(0, i), name: full.slice(i + 1) };
}

/** tildePath shows a path under the home folder as ~/…. */
export function tildePath(path: string, home: string): string {
  if (home && (path === home || path.startsWith(home + "/"))) return "~" + path.slice(home.length);
  return path;
}

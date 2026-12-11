// Mirrors core/github/login.go, so the window only looks up text that can
// be a GitHub login (brief, lesson 1: pasted whitespace, @, profile URLs).
const LOGIN = /^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?$/;

export function normalizeLogin(input: string): string | null {
  let s = input.trim();
  s = s.replace(/^https?:\/\//i, "").replace(/^(www\.)?github\.com\//i, "");
  s = s.split(/[/?#]/)[0] ?? "";
  s = s.replace(/^@/, "").trim();
  return LOGIN.test(s) ? s : null;
}

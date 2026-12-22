// What to say about the optional GitHub token (spec §3.5).
import { TokenAccess } from "$bindings/starvault/core/github/models";
import type { Summary, TokenState } from "$bindings/starvault/core/vault/models";
import { count, longDate, parseTime } from "./format";

/** tokenLine: "Connected as @maya-dev · checks every hour · expires 10 March 2027". */
export function tokenLine(t: TokenState): string {
  const exp = parseTime(t.info.expiresAt);
  switch (t.status) {
    case "ok":
      return [`Connected as @${t.info.login}`, "checks every hour", exp ? `expires ${longDate(exp)}` : "never expires"].join(" · ");
    case "stopped":
      return exp && exp.getTime() <= Date.now()
        ? `Your GitHub token expired on ${longDate(exp)}. StarVault carries on without it.`
        : "GitHub no longer accepts your token. StarVault carries on without it.";
    case "unreadable":
      return `StarVault couldn't read the token for @${t.info.login} from this computer's password store, so it carries on without it.`;
    default:
      return "None. StarVault works without one; with one, long star lists are checked every hour.";
  }
}

/** tokenWarning is said about a token that can do more than read. */
export function tokenWarning(t: TokenState): string {
  switch (t.info.access) {
    case TokenAccess.TokenChangesRepos:
      return "This token can change your repos. StarVault only needs to read, so a read-only one is safer.";
    case TokenAccess.TokenWrites:
      return "This token can change things on your GitHub account. StarVault only needs to read, so a read-only one is safer.";
    default:
      return "";
  }
}

/** tokenNotice is the one thing to say about the token in the library now. */
export function tokenNotice(s: Summary): { text: string; button: string } | null {
  const t = s.token;
  switch (t.notice) {
    case "offer": {
      const slow = s.fullPassHours > 1 ? `takes about ${s.fullPassHours} hours` : "uses most of what GitHub allows in an hour";
      return {
        text: `Checking ${count(s.stars)} stars without a GitHub token ${slow}. A read-only token lets StarVault check everything every hour. It takes about a minute.`,
        button: "Add a token…",
      };
    }
    case "expiring": {
      const exp = parseTime(t.info.expiresAt);
      return { text: `Your GitHub token expires on ${exp ? longDate(exp) : "a day soon"}. After that, StarVault carries on without it.`, button: "Add a new token…" };
    }
    case "stopped":
      return { text: tokenLine(t), button: "Add a new token…" };
    default:
      return null;
  }
}

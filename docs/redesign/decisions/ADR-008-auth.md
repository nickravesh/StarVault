# ADR-008: Authentication: anonymous first, an optional read-only token in the OS keychain, a sign-in app later

**Status:** accepted (owner decision on the sign-in app, 2026-12-10) · **Requirements:** R7, R11

## Context

The prototype:
- asked for a token in the wizard with the promise "Required for private repos", which was untrue (gotchas B9);
- stored it in plaintext in a world-readable file;
- returned it to the webview (B10).

A device sign-in ("enter this code on github.com") needs a registered GitHub OAuth App or GitHub App whose public id ships with StarVault. **Owner decision:** "not right now, but maybe later."

## Options

| Option | For | Against |
|---|---|---|
| Required sign-in up front | Higher limits from the start | Friction in the first minute (principle 7). Most users don't need it. Needs a registered app anyway. |
| Device sign-in, in context | The friendliest | **Needs a registered app**, which is deferred by the owner |
| **An optional read-only personal token, offered in context, with guided creation** | No app registration. The user stays in control. A fine-grained token can be limited to public read-only. | About a minute of work on GitHub. Tokens expire, so renewal must be handled gracefully. |

## Decision

- **Anonymous by default.** Most star lists fit in the anonymous budget, because page 1 is checked first and the rest round-robin (ADR-006).
- **Offer a token** only when it helps: the hourly limit was hit, or there are more than about 1,500 stars across profiles. Guided creation (spec §3.5):
  - open GitHub's token page;
  - list the exact choices (fine-grained, public repositories read-only, no permissions);
  - paste the token.

  A classic token with no scopes also works (G11).
- **Before saving**, check it (`/rate_limit`, `/user`, the expiry date, and scopes for classic tokens). Warn if it can write.
- **Storage:** the OS keychain only. **On Linux without Secret Service**, there's no plaintext fallback: the token lasts for the session, and Settings says so.
- **Use:** sent only to `api.github.com`. **Git transfers stay anonymous**, so the token never appears in git config, URLs, process arguments, the environment or git's error output.
- **Expiry:** one mention in the summary line 7 days before. After expiry, StarVault works anonymously and offers **Add a new token**. Nothing breaks.
- **Remove token** deletes it and links to GitHub's token settings to revoke it.
- **Prototype import:** the token moves into the keychain and is removed from `config.json`. The user is told, including that older backups may still contain it.

## Later: a sign-in app

When the owner registers an app, `connectGitHub()` adds a device sign-in as a second way to obtain the same kind of credential. It enters the core through the same path as `setToken`, so storage, use and expiry handling don't change. A GitHub App with expiring user tokens would then be preferred.

Private repos (also later) would need broader access and authenticated git transfers, through a host-scoped credential helper over a pipe. That's a separate future decision.

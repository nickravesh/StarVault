# ADR-009: History policy, disk guard, space limit and runaway guard

**Status:** accepted (revised after critique; trade-off accepted by the owner on 2026-12-10). The thresholds are working assumption S1 ([assumptions.md](../assumptions.md)). · **Owner input:** "prefer the full history, except for the repos that are too large, but user should be notified of the status of each repo"

## Context

The prototype had one MB threshold, with a default of 1 MB against a comment saying 50 (gotchas B1), and a binary choice: latest files or skip. The owner prefers full history.

## Decision

| Estimate (GitHub `size`) | Default | The user is told |
|---|---|---|
| ≤ 1 GB | Full history | Nothing special |
| 1–8 GB | **Current version only**, automatically | A notice: "N repos kept as current version only to save X GB". Each repo's sentence says that earlier versions and rewrite protection need full history. **Get full history** works on one repo or many. |
| > 8 GB, or past the space limit or the disk margin | **Needs your OK** | Listed with both sizes and the free space |

- **Disk margin:** keep at least max(10 GB, 5% of the volume) free, **capped at 50 GB**. On a 2 TB disk, 5% would reserve 100 GB, which an expert critic rightly called absurd.
- **Space limit:** optional, and off by default. It's offered on first run when the estimate is more than a quarter of free space.
- **Settings → Advanced:**
  - thresholds, as closed choices, including **"Always keep full history"** (still bounded by the margin);
  - margin choices (5, 10, 25 or 50 GB, or automatic).

  Changing a threshold re-evaluates **held repos only**. Nothing is ever downgraded (principle 1).
- **Before checkout:** check the tree size and file count. More than 4× the estimate means hold (a decompression bomb or a bad estimate).
- **Runaway guard:** if preserving rewrites would grow a repo by more than max(1 GB, its size) in 24 h, stop updating it and hold it with a sentence. What's preserved stays.

## Why these numbers

**[assumption S1]** Most starred repos are under 100 MB. Repos over 1 GB are rare but dominate total size. The owner chose to verify this later (experiment E2):
- sample 3–5 real star lists;
- plot the size distribution and the cumulative size;
- clone 30 repos to compare the estimate with the measured size.

If 1 GB holds back more than about 2% of repos, raise it.

## What "current version only" gives up

For 1–8 GB repos, the default is the files as they are now, plus deletion protection, but **not rewrite protection**.

**Owner decision (2026-12-10):** "yes for that size, it's OK, but the user should be aware of it." So the trade-off is said at every level: the first-run breakdown, the notice, the row label, the repo's sentence, and the `is:current-only` filter (spec §3.9). **Get full history** is always one click away.

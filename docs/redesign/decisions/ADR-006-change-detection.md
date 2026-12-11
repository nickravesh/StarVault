# ADR-006: Change detection: the star list is the change feed

**Status:** accepted, **revised after critique** · **Requirements:** R2, R7

## Context

Freshness needs to know which of thousands of repos changed, without making thousands of requests every hour. Anonymous API use is limited to 60 requests an hour. The prototype's only network logic was a single pagination loop (`app.go → SyncMetadata`).

## Decision

1. **Hourly per source:** page through the starred list, 100 repos per request, with a stored ETag **per page**.
   - **Page 1 first.** The list is newest-first, so new stars always arrive within the hour, even when the rest is round-robined (G3).
   - The starred list carries every field the design needs, including the starred-at time with `star+json` (G2).
   - **Budget as if every page costs a request**, because star counts change most pages within an hour (G4). 304s are a bonus (G1).
2. **A repo is due when the listing's `pushed_at` differs from `pushed_at_seen`.** That's an equality check against the value recorded when its last update started, not "newer than our clock", so skew and lag can't lose a push.
3. **Daily safety check.** Every repo is fetched at least every 24 h (±2 h of jitter). Tag pushes and branch deletions are assumed to move `pushed_at` (G9). If they don't, their exposure window is a day, and the docs say so. Archived repos are checked weekly (G12).
4. **Manual repos** are checked by id in batches under the governor. With a token, one GraphQL query covers up to 100 node ids (G11).
5. **Disappearance** follows strict rules (system design §3.2):
   - only after complete listings;
   - two consecutive absences;
   - a circuit breaker at 5% or 50 repos;
   - errors mean unknown;
   - confirmation an hour apart;
   - reappearance only by the same id.

## Budget

| Stars | Requests per hour | Behaviour |
|---|---|---|
| 1,284 stars, anonymous | 13 pages an hour, plus manual repos and disappearance checks (usually 0–2) | Fits within 60 an hour, even if every page costs a request |
| Over about 1,500 stars, or several profiles | — | The token offer appears (5,000 requests an hour, ADR-008) |
| Anonymous, beyond the budget | Page 1 of each source hourly; the other pages round-robin | The summary says how long a full pass takes. New stars are never late. Never silently stale. |

# ADR-010: Status is derived from facts, never stored

**Status:** accepted · **Requirements:** R8 · **Lessons:** gotchas B5, B6, data-model status table

## Context

The prototype stored status strings that drifted from reality:
- `syncing` stayed forever after a quit;
- `error` had no exit;
- the UI patched statuses optimistically and then overwrote them on reload.

## Decision

Store **facts**:
- upstream state;
- hold and allow;
- last updated and last checked;
- `problem_since` and the problem;
- folder state;
- the in-flight operation.

Compute `Status` with one pure function (system design §2), used by the API, the UI and the CLI.

**Safe** is defined narrowly: everything StarVault has seen is stored. Facts that Safe doesn't cover (an older folder version, LFS content, files the filesystem can't hold) add a clause to the status sentence. They never add a sixth status word.

**Can't update** begins after 24 h of failures. Daily retries continue, and success clears it. A weekend offline or a GitHub incident can't strand a repo, and offline failures never count (system design §3.8).

## Consequences

- Statuses can't contradict facts, and a restart can't strand a repo in a transient state.
- The pure function is exhaustively unit-tested against a table of fact combinations.
- Sorting and filtering by status use an SQL expression that mirrors the function. Both are tested against the same table.

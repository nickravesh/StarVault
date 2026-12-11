# ADR-001: Product form: one desktop process with a window and a tray, around a UI-independent core

**Status:** accepted (2026-12-10; revised after critique and owner decisions) · **Requirements:** R2, R3, R10 · **Owner input:** "We need a full application window."

## Context

A living archive has to keep working when nobody is looking at it (story 1.2). The owner requires a full window. The prototype was a window-only app, so work stopped when it was quit, and it had no background presence ([architecture.md](../../architecture.md)).

## Options

| Option | For | Against |
|---|---|---|
| A. Window-only app (as today) | Simplest | Updates stop when the window closes, so R2 fails. |
| **B. One process: window plus menu bar/tray, optional launch at login** | Matches what people expect from sync-style apps. One binary. The only protocol is the CLI socket. | Quitting from the tray stops updates. That's honest, and it's explained once. |
| C. Background daemon plus a separate window client | Updates survive the window *and* the tray | Two processes, a versioned local protocol, service installation on three OSes, and harder support |
| D. CLI or daemon only | Light | The owner explicitly wants a window. |

## Decision

**B.** The core is a Go library with no UI dependencies, so C remains possible later without a rewrite. The CLI ships in roadmap phase 4. It talks to the running app over a user-only local socket, and read-only commands can open the index directly.

## Consequences

- The first close shows a sheet that asks, with both choices visible, whether to keep updating in the background and whether to start at login. Nothing about background behaviour is decided silently (design log D3).
- **Linux is a launch platform** (owner decision), so the tray must work there too. **Linux without a tray** (for example stock GNOME without the AppIndicator extension): StarVault detects that there's no StatusNotifier host. Closing the window then minimises it rather than hiding it, so there's never an invisible process with no way to quit it. Settings explains this.
- Quitting from the tray stops updates. On the next launch, if anything was overdue, the summary line says "Updates were paused while StarVault was quit".

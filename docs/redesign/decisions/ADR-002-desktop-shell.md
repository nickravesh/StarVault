# ADR-002: Desktop shell: keep Go and Svelte, move to Wails v3

**Status:** accepted (owner decision, 2026-12-10) · **Requirements:** R1–R3, R10, ADR-001

## Context

The prototype uses Wails v2, a Go backend and a Svelte 5 UI. Onboarding showed it builds and runs cleanly on macOS ([development.md](../../development.md)). Wails v2 has **no system tray or menu-bar support**, so it can't meet ADR-001.

**Owner decisions:**
- "Wails 3 is ready, and also no Tauri, I want it with golang."
- Linux "should also support", so macOS, Windows and Linux are all launch platforms.

## Options considered

| Option | Tray and background | Footprint | Reuse | Verdict |
|---|---|---|---|---|
| Wails v2 (current) | No tray | Small (system webview) | Everything | Fails ADR-001 |
| **Wails v3** | Tray, multiple windows, system events, notifications | Small | Go core, Svelte UI | **Chosen.** The owner confirms it's ready (assumption P1). |
| Tauri 2 (Rust shell, Go sidecar) | Stable | Small | Svelte UI | **Rejected by the owner:** the app stays in Go. |
| Electron | Mature | Large (about 150 MB of Chromium) | Svelte UI | Rejected: footprint and memory work against "speed is a feature". |
| Native UI per platform | Best fit | Smallest | None | Rejected: three UIs for a one-person project |

## Decision

- **Wails v3, Go only, with no second stack and no fallback shell.**
- If a platform feature turns out to be missing or weak in Wails v3, it's filled with a Go library behind the same core interface (system design §3.10), never by switching stacks.
- **Phase 1 integration checklist.** It replaces the earlier go/no-go spike, and is run on macOS, Windows, Ubuntu (stock GNOME) and KDE:
  - tray, and hide on close;
  - the no-tray fallback on stock GNOME;
  - launch at login and notifications;
  - native file dialogs, and dragging URLs onto the window;
  - a 10,000-row virtualised list scrolling smoothly from SQLite with FTS5 (P3);
  - a sandboxed `srcdoc` frame with no bridge;
  - the WebView2 runtime on Windows, and WebKitGTK on Linux.
- Wails v3 still needs cgo on macOS and Linux, so release builds use a CI matrix with one runner per OS.

## Why not change for its own sake

The prototype's stack was the right family: a small native-webview app in a language with a great concurrency story. Only the missing tray forces a move, so we take the smallest move that fixes it.

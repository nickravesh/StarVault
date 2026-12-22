// Platform conventions (spec §7, §10): ⌘ and ⌥ on macOS, Ctrl and Alt
// elsewhere. App names such as Finder come from Go's single table.

// The webview knows from the start. Wails tells the page only once it has
// loaded, so on a slow start System.IsMac() still says no here, and every ⌘
// shortcut was ignored.
export const isMac = /Mac/.test(navigator.platform);
export const isWindows = /Win/.test(navigator.platform);

/** The primary modifier key: ⌘ on macOS, Ctrl elsewhere. */
export function hasMod(e: KeyboardEvent): boolean {
  return isMac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey;
}

/** isAdding says whether a click adds to a selection: ⌘-click or Ctrl-click. */
export function isAdding(e: MouseEvent): boolean {
  return isMac ? e.metaKey : e.ctrlKey;
}

/** Shortcut labels for buttons and tooltips. */
export const keys = {
  mod: isMac ? "⌘" : "Ctrl+",
  alt: isMac ? "⌥" : "Alt+",
  shift: isMac ? "⇧" : "Shift+",
  ret: isMac ? "↩" : "Enter",
  del: isMac ? "⌫" : "Backspace",
};

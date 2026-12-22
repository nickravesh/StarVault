// Platform conventions (spec §7, §10): ⌘ and ⌥ on macOS, Ctrl and Alt
// elsewhere. App names such as Finder come from Go's single table.
import { System } from "@wailsio/runtime";

function detectMac(): boolean {
  try {
    return System.IsMac();
  } catch {
    return /Mac/.test(navigator.userAgent);
  }
}

export const isMac = detectMac();

/** The primary modifier key: ⌘ on macOS, Ctrl elsewhere. */
export function hasMod(e: KeyboardEvent): boolean {
  return isMac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey;
}

/** Shortcut labels for buttons and tooltips. */
export const keys = {
  mod: isMac ? "⌘" : "Ctrl+",
  alt: isMac ? "⌥" : "Alt+",
  shift: isMac ? "⇧" : "Shift+",
  ret: isMac ? "↩" : "Enter",
  del: isMac ? "⌫" : "Backspace",
};

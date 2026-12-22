// Links dropped on the window. A web page's own answer to a dropped link is
// to go there, which would replace StarVault, so that never happens: a link
// is offered to whoever takes drops, and anything else is refused.
const LINKS = ["text/uri-list", "text/plain"];

const inField = (t: EventTarget | null) => t instanceof Element && !!t.closest("input, textarea, [contenteditable]");

/** droppedText is the dropped links (or text), one a line. */
export function droppedText(d: DataTransfer | null): string {
  if (!d || own || d.types.includes("Files")) return "";
  const uris = d
    .getData("text/uri-list")
    .split(/\r?\n/)
    .filter((l) => l.trim() && !l.startsWith("#"));
  return uris.length ? uris.join("\n") : d.getData("text/plain").trim();
}

// Something dragged from the window itself, such as selected text, isn't
// something to add.
let own = false;

export function takesDrop(d: DataTransfer | null): boolean {
  return !!d && !own && !d.types.includes("Files") && LINKS.some((t) => d.types.includes(t));
}

/** guardDrops stops the page from ever opening what's dropped on it. */
export function guardDrops() {
  window.addEventListener("dragstart", () => (own = true), true);
  window.addEventListener("dragend", () => (own = false), true);
  window.addEventListener("dragover", (e) => {
    if (e.defaultPrevented || inField(e.target)) return;
    e.preventDefault();
    if (e.dataTransfer) e.dataTransfer.dropEffect = "none";
  });
  window.addEventListener("drop", (e) => {
    if (!inField(e.target)) e.preventDefault();
  });
}

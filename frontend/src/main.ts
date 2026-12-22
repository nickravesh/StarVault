import { mount } from "svelte";
import "./app.css";
import App from "./App.svelte";
import { VS } from "$lib/api";
import { guardDrops } from "$lib/drop";

// Errors in the window go to StarVault's log, next to the core's.
function report(message: string) {
  VS.ReportError(message).catch(() => {});
}
window.addEventListener("error", (e) => report(`${e.message} (${e.filename}:${e.lineno}:${e.colno})\n${e.error?.stack ?? ""}`));
window.addEventListener("unhandledrejection", (e) => {
  const r = e.reason as { stack?: string } | undefined;
  report(`unhandled rejection: ${r?.stack ?? String(e.reason)}`);
});

guardDrops();

try {
  mount(App, { target: document.getElementById("app")! });
} catch (e) {
  report(`mount failed: ${(e as Error)?.stack ?? String(e)}`);
  throw e;
}

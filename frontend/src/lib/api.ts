// The one place the window talks to Go. Every method of the bound
// VaultService is re-exported as VS; problems arrive as the rejection's
// cause and are read with asProblem.
import { Events } from "@wailsio/runtime";
import * as VS from "$bindings/starvault/vaultservice";
import { VaultChange, VaultProgress } from "$bindings/events";
import type { Problem } from "$bindings/starvault/core/domain/models";
import type { Change, Progress } from "$bindings/starvault/core/vault/models";

export { VS };

/** asProblem reads the typed problem a Go method returned. */
export function asProblem(err: unknown): Problem {
  const cause = (err as { cause?: unknown } | null)?.cause;
  if (cause && typeof cause === "object" && "code" in cause && "sentence" in cause) {
    return cause as Problem;
  }
  const detail = err instanceof Error ? err.message : String(err);
  return {
    code: "internal",
    scope: "vault",
    sentence: "Something went wrong inside StarVault.",
    detail,
    retry: { kind: "" },
    actions: [],
  } as unknown as Problem;
}

/** onChange calls fn whenever the vault's index moves to a new revision. */
export function onChange(fn: (c: Change) => void): () => void {
  return Events.On(VaultChange, (e) => fn(e.data));
}

/** onProgress calls fn with download progress. It's never stored. */
export function onProgress(fn: (p: Progress) => void): () => void {
  return Events.On(VaultProgress, (e) => fn(e.data));
}

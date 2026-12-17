<script lang="ts">
  // Opens the last vault, or shows the welcome screen when there's none.
  import { onMount } from "svelte";
  import Welcome from "$lib/Welcome.svelte";
  import Library from "$lib/Library.svelte";
  import VaultProblem from "$lib/VaultProblem.svelte";
  import FirstClose from "$lib/FirstClose.svelte";
  import { VS, asProblem } from "$lib/api";
  import type { Problem } from "$bindings/starvault/core/domain/models";
  import type { VaultInfo } from "$bindings/starvault/core/vault/models";

  let screen = $state<"loading" | "welcome" | "library" | "problem">("loading");
  let vault = $state<VaultInfo | null>(null);
  let firstRun = $state(false);
  let problem = $state<Problem | null>(null);

  async function boot() {
    try {
      vault = await VS.OpenLastVault();
      screen = "library";
    } catch (e) {
      const p = asProblem(e);
      if (p.code === "vault.none") {
        screen = "welcome";
      } else {
        problem = p;
        screen = "problem";
      }
    }
  }

  onMount(boot);
</script>

<FirstClose />

{#if screen === "welcome"}
  <Welcome
    oncreated={(v, first) => {
      vault = v;
      firstRun = first;
      screen = "library";
    }}
  />
{:else if screen === "library" && vault}
  <Library {vault} {firstRun} />
{:else if screen === "problem" && problem}
  <VaultProblem {problem} onretry={boot} onchoose={() => (screen = "welcome")} />
{/if}

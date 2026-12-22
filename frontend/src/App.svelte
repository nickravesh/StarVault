<script lang="ts">
  // Opens the last vault, or shows the welcome screen when there's none.
  import { onMount } from "svelte";
  import Welcome from "$lib/Welcome.svelte";
  import Library from "$lib/Library.svelte";
  import VaultProblem from "$lib/VaultProblem.svelte";
  import FirstClose from "$lib/FirstClose.svelte";
  import Diagnostics from "$lib/Diagnostics.svelte";
  import { Events } from "@wailsio/runtime";
  import { ShellCommand } from "$bindings/events";
  import { VS, asProblem } from "$lib/api";
  import type { Problem } from "$bindings/starvault/core/domain/models";
  import type { VaultInfo } from "$bindings/starvault/core/vault/models";

  let screen = $state<"loading" | "welcome" | "library" | "problem">("loading");
  let vault = $state<VaultInfo | null>(null);
  let firstRun = $state(false);
  let problem = $state<Problem | null>(null);
  // Bumped when the vault is opened again (Rebuild index, Use existing
  // vault folder), so the library starts afresh.
  let generation = $state(0);

  function reopened(v: VaultInfo) {
    vault = v;
    generation++;
    screen = "library";
  }

  // A vault that moved: open it where it is now.
  async function openAt(path: string) {
    try {
      reopened(await VS.OpenVault(path));
    } catch (e) {
      problem = asProblem(e);
      screen = "problem";
    }
  }

  async function rebuild() {
    try {
      reopened(await VS.RebuildIndex());
    } catch (e) {
      problem = asProblem(e);
      screen = "problem";
    }
  }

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

  // Diagnostics are for when things go wrong, so they open on any screen.
  let diagnosing = $state(false);

  onMount(() => {
    boot();
    return Events.On(ShellCommand, (e) => {
      if (e.data === "diagnostics") diagnosing = true;
    });
  });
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
  {#key generation}
    <Library {vault} {firstRun} onreopen={reopened} />
  {/key}
{:else if screen === "problem" && problem}
  <VaultProblem {problem} onretry={boot} onrebuild={rebuild} onopen={openAt} onchoose={() => (screen = "welcome")} ondiagnose={() => (diagnosing = true)} />
{/if}
{#if diagnosing}<Diagnostics onclose={() => (diagnosing = false)} />{/if}

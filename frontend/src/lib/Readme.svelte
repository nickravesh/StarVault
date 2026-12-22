<script lang="ts">
  // A repo's README (system design §5.2), in a frame that runs no scripts
  // and can't reach the app. Images on other servers load only when asked,
  // because loading one tells that server who is reading.
  import { VS, asProblem } from "./api";
  import { showImages } from "./images.svelte";
  import { plural } from "./format";
  import { isWindows } from "./platform";
  import type { View } from "$bindings/starvault/core/readme/models";

  type Props = {
    id: number;
    name: string;
    /** when the repo's copy last changed, to read the README again */
    updatedAt: string;
    /** shown over the library rather than in the detail pane */
    large?: boolean;
    ontoggle: () => void;
  };
  let { id, name, updatedAt, large = false, ontoggle }: Props = $props();

  let view = $state<View | null>(null);
  let error = $state("");
  // Said only when it takes a while, such as a drive waking up.
  let slow = $state(false);
  let images = $derived(showImages.has(id));

  // The frame has no origin, so nothing in it counts as the app's. On Windows
  // it has the app's: Wails doesn't hear of a click on a link otherwise
  // (docs/gotchas.md). It runs no scripts either way.
  const sandbox = isWindows ? "allow-same-origin" : "";

  $effect(() => {
    void updatedAt;
    const [repo, withImages] = [id, images];
    let current = true;
    const timer = setTimeout(() => (slow = true), 400);
    VS.Readme(repo, withImages)
      .then((v) => {
        if (current) [view, error] = [v, ""];
      })
      .catch((e) => {
        if (current) [view, error] = [null, asProblem(e).sentence];
      })
      .finally(() => {
        clearTimeout(timer);
        if (current) slow = false;
      });
    return () => {
      current = false;
      clearTimeout(timer);
      slow = false;
    };
  });
</script>

<section class="flex min-h-0 flex-col {large ? 'h-full' : 'min-h-[340px] flex-1'}" aria-labelledby="readme-h-{large}">
  <div class="flex items-baseline gap-3 {large ? 'border-b px-4 py-2' : 'mb-1'}">
    <h3 id="readme-h-{large}" class="m-0 min-w-0 truncate font-medium">
      {large ? name : "README"}{#if large && view?.name}<span class="text-muted-foreground font-normal">&nbsp;· {view.name}</span>{/if}
    </h3>
    <span class="flex-1"></span>
    {#if view && view.remoteImages > 0 && !images}
      <button
        type="button"
        class="text-link shrink-0 hover:underline"
        title="Loads {plural(view.remoteImages, 'image', 'images')} from other servers, which tells them you're reading this"
        onclick={() => showImages.add(id)}>Show images</button
      >
    {/if}
    {#if view?.address || large}
      <button type="button" class="text-link shrink-0 hover:underline" title={large ? "Esc" : "Space"} onclick={ontoggle}>
        {large ? "Close" : "Larger"}
      </button>
    {/if}
  </div>
  {#if error}
    <p class="m-0 {large ? 'p-4' : ''}" role="alert">{error}</p>
  {:else if view && !view.address}
    <p class="text-muted-foreground m-0 {large ? 'p-4' : ''}">This repo has no README.</p>
  {:else if view}
    <iframe
      {sandbox}
      src={view.address}
      title="README of {name}"
      referrerpolicy="no-referrer"
      class="min-h-0 w-full flex-1 border-0 {large ? 'mx-auto max-w-[820px] px-4 pt-4' : ''}"
    ></iframe>
    {#if view.truncated}
      <p class="text-muted-foreground m-0 {large ? 'px-4 py-1.5' : 'mt-1'}">This is the start of a very long README. The rest is in the folder.</p>
    {/if}
  {:else if slow}
    <p class="text-muted-foreground m-0 {large ? 'p-4' : ''}" role="status">Reading the README…</p>
  {/if}
</section>

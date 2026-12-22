<script lang="ts" module>
  export type MenuItem = { label: string; run: () => void; keys?: string; checked?: boolean };
</script>

<script lang="ts">
  // A button with a small menu: arrow keys move, Escape closes it, and
  // focus goes back to the button.
  import { tick, type Snippet } from "svelte";

  type Props = {
    items: MenuItem[];
    label?: string;
    class?: string;
    /** where the menu opens. */
    side?: "above" | "below";
    children: Snippet;
  };
  let { items, label, class: cls = "", side = "below", children }: Props = $props();

  let open = $state(false);
  let area = $state<HTMLElement | null>(null);
  let button = $state<HTMLButtonElement | null>(null);
  let menu = $state<HTMLElement | null>(null);

  const entries = () => [...(menu?.querySelectorAll<HTMLElement>("[role^=menuitem]") ?? [])];

  /** show opens the menu, on its first or last item. */
  export async function show(last = false) {
    open = true;
    await tick();
    entries().at(last ? -1 : 0)?.focus();
  }

  function close() {
    open = false;
    button?.focus();
  }

  function onkeydown(e: KeyboardEvent) {
    const all = entries();
    const i = all.indexOf(document.activeElement as HTMLElement);
    switch (e.key) {
      case "ArrowDown":
        all[(i + 1) % all.length]?.focus();
        break;
      case "ArrowUp":
        all[(i - 1 + all.length) % all.length]?.focus();
        break;
      case "Home":
        all[0]?.focus();
        break;
      case "End":
        all.at(-1)?.focus();
        break;
      case "Escape":
        close();
        break;
      default:
        // Return and Space press the item; nothing else reaches the list.
        if (e.key !== "Tab") e.stopPropagation();
        return;
    }
    e.preventDefault();
    e.stopPropagation();
  }
</script>

<svelte:window
  onpointerdown={(e) => {
    if (open && !area?.contains(e.target as Node)) open = false;
  }}
/>

<span bind:this={area} class="relative">
  <button
    bind:this={button}
    type="button"
    class={cls}
    aria-label={label}
    aria-haspopup="menu"
    aria-expanded={open}
    onclick={() => (open ? (open = false) : show())}
    onkeydown={(e) => {
      if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
      e.preventDefault();
      e.stopPropagation();
      show(e.key === "ArrowUp");
    }}>{@render children()}</button
  >
  {#if open}
    <div
      bind:this={menu}
      class="bg-background absolute right-0 z-10 flex w-max flex-col rounded-md border p-1 shadow-lg {side === 'above'
        ? 'bottom-full mb-1.5'
        : 'top-full mt-1.5'}"
      role="menu"
      tabindex="-1"
      {onkeydown}
      onfocusout={(e) => {
        if (e.relatedTarget && !area?.contains(e.relatedTarget as Node)) open = false;
      }}
    >
      {#each items as it (it.label)}
        <button
          type="button"
          role={it.checked === undefined ? "menuitem" : "menuitemcheckbox"}
          aria-checked={it.checked}
          tabindex="-1"
          class="item"
          onclick={() => {
            close();
            it.run();
          }}
        >
          {#if it.checked !== undefined}<span class="w-4" aria-hidden="true">{it.checked ? "✓" : ""}</span>{/if}
          <span class="flex-1">{it.label}</span>
          {#if it.keys}<span class="text-muted-foreground pl-6">{it.keys}</span>{/if}
        </button>
      {/each}
    </div>
  {/if}
</span>

<style>
  .item {
    display: flex;
    padding: 4px 10px;
    border-radius: 4px;
    text-align: left;
    color: var(--foreground);
  }
  .item:hover,
  .item:focus {
    background: var(--selection);
    outline: none;
  }
</style>

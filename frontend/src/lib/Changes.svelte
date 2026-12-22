<script lang="ts">
  // What the user changed in a repo's folder (spec §2, Show changes): their
  // commits, and the files they haven't committed. It only lists; their
  // editor or git shows the lines.
  import { VS, asProblem } from "./api";
  import { exact, plural } from "./format";
  import type { FolderChanges } from "$bindings/starvault/core/gitengine/models";

  type Props = { id: number; /** changes whenever the folder may have */ stamp: string };
  let { id, stamp }: Props = $props();

  let changes = $state<FolderChanges | null>(null);
  let error = $state("");

  $effect(() => {
    void stamp;
    let current = true;
    VS.Changes(id)
      .then((c) => {
        if (current) [changes, error] = [c, ""];
      })
      .catch((e) => {
        if (current) [changes, error] = [null, asProblem(e).sentence];
      });
    return () => (current = false);
  });

  const KIND: Record<string, string> = { new: "new", deleted: "deleted", renamed: "renamed", changed: "changed" };
</script>

<div class="mt-1.5 border-t pt-1.5">
  {#if error}
    <p class="m-0" role="alert">{error}</p>
  {:else if changes}
    {@const files = changes.files.length + changes.moreFiles}
    {@const commits = changes.commits.length + changes.moreCommits}
    {#if commits > 0}
      <p class="m-0 font-medium">{plural(commits, "commit", "commits")} of yours{changes.branch ? ` on ${changes.branch}` : ""}</p>
      <ul class="m-0 mb-1.5 max-h-32 list-none overflow-y-auto p-0">
        {#each changes.commits as c (c.id)}
          <li class="flex gap-2" title={exact(c.at ?? "")}>
            <code class="text-muted-foreground shrink-0 font-mono text-[11px] leading-[inherit]" data-selectable>{c.id.slice(0, 7)}</code>
            <span class="min-w-0 truncate" data-selectable>{c.subject}</span>
          </li>
        {/each}
        {#if changes.moreCommits > 0}<li class="text-muted-foreground">and {changes.moreCommits.toLocaleString()} more</li>{/if}
      </ul>
    {/if}
    {#if files > 0}
      <p class="m-0 font-medium">{plural(files, "file", "files")} not committed</p>
      <ul class="m-0 max-h-48 list-none overflow-y-auto p-0">
        {#each changes.files as f (f.path)}
          <li class="flex gap-2" title={f.from ? `${f.path}, was ${f.from}` : f.path}>
            <span class="min-w-0 flex-1 truncate" data-selectable>{f.path}</span>
            <span class="text-muted-foreground shrink-0">{KIND[f.kind] ?? f.kind}</span>
          </li>
        {/each}
        {#if changes.moreFiles > 0}<li class="text-muted-foreground">and {changes.moreFiles.toLocaleString()} more</li>{/if}
      </ul>
    {/if}
    {#if files + commits === 0}
      <p class="m-0">
        {changes.branch ? `Nothing in it is changed. It's on the branch ${changes.branch}.` : "Nothing in it is changed. It's on no branch."}
      </p>
    {/if}
  {/if}
</div>

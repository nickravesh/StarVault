<script lang="ts">
  import RepoCard from './RepoCard.svelte';
  import type { Repo } from '../stores/repoStore';

  let { repos }: { repos: Repo[] } = $props();
</script>

<div class="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4 2xl:grid-cols-5 gap-6 pb-20">
    {#each repos as repo (repo.id)}
        <RepoCard {repo} />
    {/each}
</div>
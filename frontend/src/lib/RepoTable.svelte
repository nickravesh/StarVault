<script lang="ts">
  import * as Table from "$lib/components/ui/table";
  import { Badge } from "$lib/components/ui/badge";
  import { Button } from "$lib/components/ui/button";
  import { FolderOpen, RefreshCw, MoreHorizontal } from "lucide-svelte";
  import type { Repo } from "../stores/repoStore";
  
  // Svelte 5 Props
  let { repos }: { repos: Repo[] } = $props();

  // Helper to format date
  const formatDate = (dateStr: string | undefined) => {
    if (!dateStr) return "Never";
    return new Date(dateStr).toLocaleDateString(); // Simple formatting
  };
</script>

<div class="rounded-md border bg-card/50">
  <Table.Root>
    <Table.Header>
      <Table.Row>
        <Table.Head class="w-[300px]">Repository</Table.Head>
        <Table.Head>Status</Table.Head>
        <Table.Head>Size</Table.Head>
        <Table.Head>Local Path</Table.Head>
        <Table.Head class="text-right">Actions</Table.Head>
      </Table.Row>
    </Table.Header>
    <Table.Body>
      {#each repos as repo (repo.id)}
        <Table.Row>
          <Table.Cell class="font-medium">
            <div class="flex flex-col">
              <span class="font-bold">{repo.name.split('/')[1] || repo.name}</span>
              <span class="text-[10px] text-muted-foreground">{repo.name.split('/')[0] || 'Owner'}</span>
            </div>
          </Table.Cell>
          
          <Table.Cell>
            <Badge variant={repo.status === 'synced' ? 'default' : 'outline'} class="capitalize text-[10px]">
              {repo.status || 'Pending'}
            </Badge>
          </Table.Cell>
          
          <Table.Cell>
            {(repo.size_kb / 1024).toFixed(1)} MB
          </Table.Cell>
          
          <Table.Cell class="text-xs text-muted-foreground truncate max-w-[200px]" title={repo.local_path}>
            {repo.local_path}
          </Table.Cell>
          
          <Table.Cell class="text-right">
             <div class="flex justify-end gap-2">
                <Button variant="ghost" size="icon" class="h-8 w-8" title="Open in Finder">
                    <FolderOpen size={14} />
                </Button>
                <!-- Placeholder for future functionality -->
                <Button variant="ghost" size="icon" class="h-8 w-8">
                    <MoreHorizontal size={14} />
                </Button>
             </div>
          </Table.Cell>
        </Table.Row>
      {/each}
    </Table.Body>
  </Table.Root>
</div>
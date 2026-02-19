<script lang="ts">
  import { DownloadRepositories } from '../../wailsjs/go/main/App';
  import type { Repo } from '../stores/repoStore';
  import { Button } from "$lib/components/ui/button";
  import * as Table from "$lib/components/ui/table";
  import { AlertTriangle, Download, X } from "lucide-svelte";
  import { Checkbox } from "$lib/components/ui/checkbox";

  let { skippedRepos, onClose }: { skippedRepos: Repo[], onClose: () => void } = $props();

  let selectedIds = $state<number[]>([]);

  // Toggle Selection
  const toggleSelect = (id: number) => {
    if (selectedIds.includes(id)) {
        selectedIds = selectedIds.filter(i => i !== id);
    } else {
        selectedIds = [...selectedIds, id];
    }
  };

  const toggleAll = () => {
    if (selectedIds.length === skippedRepos.length) {
        selectedIds = [];
    } else {
        selectedIds = skippedRepos.map(r => r.id);
    }
  };

  const handleDownload = async () => {
    await DownloadRepositories(selectedIds);
    onClose();
  };
</script>

<div class="fixed inset-0 z-50 bg-background/80 backdrop-blur-sm flex items-center justify-center p-8">
  <div class="bg-card border shadow-2xl rounded-xl w-full max-w-2xl flex flex-col max-h-[80vh] animate-in zoom-in-95 duration-200">
    
    <!-- Header -->
    <div class="p-6 border-b flex items-start gap-4">
        <div class="h-10 w-10 bg-amber-500/10 rounded-full flex items-center justify-center shrink-0">
            <AlertTriangle class="h-5 w-5 text-amber-500" />
        </div>
        <div class="flex-1">
            <h2 class="text-lg font-bold tracking-tight">Large Repositories Detected</h2>
            <p class="text-sm text-muted-foreground mt-1">
                The following {skippedRepos.length} repositories exceed your auto-download limit. Select which ones you want to download anyway.
            </p>
        </div>
        <Button variant="ghost" size="icon" onclick={onClose}><X class="h-4 w-4"/></Button>
    </div>

    <!-- Table -->
    <div class="flex-1 overflow-y-auto p-2">
        <Table.Root>
            <Table.Header>
                <Table.Row>
                    <Table.Head class="w-[50px]">
                        <Checkbox checked={selectedIds.length === skippedRepos.length} onCheckedChange={toggleAll} />
                    </Table.Head>
                    <Table.Head>Repository</Table.Head>
                    <Table.Head>Size</Table.Head>
                </Table.Row>
            </Table.Header>
            <Table.Body>
                {#each skippedRepos as repo}
                    <Table.Row>
                        <Table.Cell>
                            <Checkbox 
                                checked={selectedIds.includes(repo.id)} 
                                onCheckedChange={() => toggleSelect(repo.id)} 
                            />
                        </Table.Cell>
                        <Table.Cell class="font-medium">{repo.name}</Table.Cell>
                        <Table.Cell class="text-amber-600 font-mono text-xs">{(repo.size_kb / 1024).toFixed(1)} MB</Table.Cell>
                    </Table.Row>
                {/each}
            </Table.Body>
        </Table.Root>
    </div>

    <!-- Footer -->
    <div class="p-6 border-t bg-muted/20 flex justify-between items-center">
        <span class="text-xs text-muted-foreground">{selectedIds.length} selected</span>
        <div class="flex gap-2">
            <Button variant="ghost" onclick={onClose}>Ignore All</Button>
            <Button onclick={handleDownload} disabled={selectedIds.length === 0} class="gap-2">
                <Download class="h-4 w-4"/> Download Selected
            </Button>
        </div>
    </div>

  </div>
</div>
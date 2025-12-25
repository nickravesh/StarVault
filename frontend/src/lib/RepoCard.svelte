<script lang="ts">
  import * as Card from "$lib/components/ui/card";
  import { Badge } from "$lib/components/ui/badge";
  import { Button } from "$lib/components/ui/button";
  import { GitBranch, HardDrive, Clock, Copy, Check, User } from "lucide-svelte";
  import type { Repo } from "../stores/repoStore";
  
  let { repo }: { repo: Repo } = $props();
  let copied = $state(false);

  // 1. Split Owner and Name
  let repoParts = $derived(repo.name.split('/'));
  let owner = $derived(repoParts.length > 1 ? repoParts[0] : 'Unknown');
  let name = $derived(repoParts.length > 1 ? repoParts[1] : repo.name);

  // Dynamic Status Color
  let statusVariant = $derived((() => {
    switch (repo.status) {
      case 'synced': return 'default';
      case 'error': return 'destructive';
      case 'syncing': return 'secondary';
      default: return 'outline';
    }
  })());

  let statusText = $derived(repo.status ? repo.status : "pending");
  let sizeDisplay = $derived(repo.size_kb > 0 ? `${(repo.size_kb / 1024).toFixed(1)} MB` : "< 1 KB");

  const copyUrl = () => {
    navigator.clipboard.writeText(repo.url);
    copied = true;
    setTimeout(() => copied = false, 2000);
  };
</script>

<Card.Root class="group flex flex-col justify-between transition-all duration-200 hover:shadow-lg hover:border-primary/50 bg-card/50 hover:bg-card">
  <Card.Header class="pb-2 space-y-0">
    <div class="flex justify-between items-start mb-2">
      <!-- 2. Owner Chip (The User Request) -->
      <div class="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-muted text-[10px] text-muted-foreground font-medium border">
        <User size={10} />
        {owner}
      </div>
      
      <Badge variant={statusVariant} class="capitalize text-[10px] h-5 px-2 shadow-none">
        {#if repo.status === 'syncing'}
          <span class="animate-pulse mr-1.5 h-1.5 w-1.5 rounded-full bg-blue-500 block"></span>
        {/if}
        {statusText}
      </Badge>
    </div>

    <div class="flex justify-between items-start gap-2">
      <!-- 3. Big Repo Title -->
      <Card.Title class="text-xl font-bold tracking-tight truncate w-full" title={name}>
        {name}
      </Card.Title>

      <Button 
        variant="ghost" 
        size="icon" 
        class="h-6 w-6 -mr-1 text-muted-foreground hover:text-foreground opacity-0 group-hover:opacity-100 transition-opacity"
        onclick={copyUrl}
        title="Copy URL"
      >
        {#if copied}
          <Check class="h-3.5 w-3.5 text-green-500" />
        {:else}
          <Copy class="h-3.5 w-3.5" />
        {/if}
      </Button>
    </div>
  </Card.Header>
  
  <Card.Content class="pb-3 pt-2">
    <div class="flex items-center gap-4 text-xs text-muted-foreground font-medium">
      <div class="flex items-center gap-1.5">
        <HardDrive size={13} class="text-primary/70" />
        <span>{sizeDisplay}</span>
      </div>
      <div class="flex items-center gap-1.5">
        <GitBranch size={13} class="text-primary/70" />
        <span>master</span>
      </div>
    </div>
  </Card.Content>

  <Card.Footer class="pt-3 border-t bg-muted/10 mt-auto flex justify-between items-center text-[10px] text-muted-foreground">
    <div class="flex items-center gap-1">
        <Clock size={11} />
        <span>Synced: Today</span>
    </div>
  </Card.Footer>
</Card.Root>
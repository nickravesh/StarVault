<script lang="ts">
  import * as Card from "$lib/components/ui/card";
  import { Badge } from "$lib/components/ui/badge";
  import { Button } from "$lib/components/ui/button";
  import { GitBranch, HardDrive, Clock, Copy, Check, User } from "lucide-svelte";
  import type { Repo } from "../stores/repoStore";
  
  let { repo }: { repo: Repo } = $props();
  let copied = $state(false);

  // Split Owner and Name
  let repoParts = $derived(repo.name.split('/'));
  let owner = $derived(repoParts.length > 1 ? repoParts[0] : 'Unknown');
  let name = $derived(repoParts.length > 1 ? repoParts[1] : repo.name);

  // Status Logic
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

<Card.Root class="group flex flex-col justify-between transition-all duration-200 hover:shadow-lg hover:border-primary/50 bg-card/50 hover:bg-card h-full overflow-hidden">
  
  <!-- HEADER: Title & Status -->
  <Card.Header class="pb-2 space-y-0">
    <div class="flex justify-between items-start gap-3">
      
      <!-- Title + Copy Button (Wrapped in min-w-0 to force truncation) -->
      <div class="flex items-center gap-1 min-w-0 flex-1">
        <Card.Title class="text-base font-bold tracking-tight truncate leading-tight" title={name}>
          {name}
        </Card.Title>
        
        <Button 
          variant="ghost" 
          size="icon" 
          class="h-5 w-5 text-muted-foreground hover:text-foreground opacity-0 group-hover:opacity-100 transition-opacity shrink-0"
          onclick={copyUrl}
          title="Copy Clone URL"
        >
          {#if copied}
            <Check class="h-3 w-3 text-green-500" />
          {:else}
            <Copy class="h-3 w-3" />
          {/if}
        </Button>
      </div>

      <!-- Status Badge (Fixed width, won't shrink) -->
      <Badge variant={statusVariant as any} class="capitalize text-[10px] h-5 px-2 shadow-none shrink-0 cursor-default border">
        {#if repo.status === 'syncing'}
          <span class="animate-pulse mr-1.5 h-1.5 w-1.5 rounded-full bg-blue-500 block"></span>
        {/if}
        {statusText}
      </Badge>
    </div>
  </Card.Header>
  
  <!-- CONTENT: Stats -->
  <Card.Content class="py-1">
    <div class="flex items-center gap-3 text-xs text-muted-foreground font-medium">
      <div class="flex items-center gap-1.5 whitespace-nowrap" title="Disk Usage">
        <HardDrive size={13} class="text-primary/70" />
        <span>{sizeDisplay}</span>
      </div>
      <div class="flex items-center gap-1.5 whitespace-nowrap" title="Default Branch">
        <GitBranch size={13} class="text-primary/70" />
        <span>master</span>
      </div>
    </div>
  </Card.Content>

  <!-- FOOTER: Owner Chip & Sync Time -->
  <Card.Footer class="pt-3 pb-3 border-t bg-muted/10 mt-auto flex justify-between items-center gap-2">
    
    <!-- Owner Chip (Truncated if too long) -->
    <div class="inline-flex items-center gap-1.5 px-2 py-1 rounded-md bg-background/50 border text-[10px] text-muted-foreground font-medium transition-colors hover:bg-background hover:text-foreground cursor-default max-w-[55%]" title={`Owner: ${owner}`}>
      <User size={11} class="shrink-0" />
      <span class="truncate">{owner}</span>
    </div>

    <!-- Sync Info -->
    <div class="flex items-center gap-1 text-[10px] text-muted-foreground cursor-default shrink-0">
        <Clock size={11} />
        <span>Synced: Today</span>
    </div>
  </Card.Footer>

</Card.Root>
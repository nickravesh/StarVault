<script lang="ts">
  import * as Card from "$lib/components/ui/card";
  import { Badge } from "$lib/components/ui/badge";
  import { Button } from "$lib/components/ui/button";
  import { GitBranch, HardDrive, Clock, Copy, Check, User } from "lucide-svelte";
  import type { Repo } from "../stores/repoStore";
  
  let { repo }: { repo: Repo } = $props();
  let copied = $state(false);

  // Marquee Measurement State
  let outerWidth = $state(0);
  let innerWidth = $state(0);
  let isHovered = $state(false);

  // Calculate distance. We subtract 16px buffer to scroll a bit past the fade
  let scrollDistance = $derived(Math.min(0, outerWidth - innerWidth - 16));
  let shouldScroll = $derived(innerWidth > outerWidth);

  let repoParts = $derived(repo.name.split('/'));
  let owner = $derived(repoParts.length > 1 ? repoParts[0] : 'Unknown');
  let name = $derived(repoParts.length > 1 ? repoParts[1] : repo.name);

  // Status Logic
  let statusVariant = $derived((() => {
    switch (repo.status) {
      case 'synced': return 'default';
      case 'error': return 'destructive';
      case 'syncing': return 'secondary';
      case 'skipped': return 'secondary';
      default: return 'outline';
    }
  })());

  let isSkipped = $derived(repo.status === 'skipped');
  let statusText = $derived(repo.status ? repo.status : "pending");
  let sizeDisplay = $derived(repo.size_kb > 0 ? `${(repo.size_kb / 1024).toFixed(1)} MB` : "< 1 KB");

  // Relative Time Logic
  const timeAgo = (dateStr: string) => {
    if (!dateStr || dateStr === "") return "Never";
    const date = new Date(dateStr);
    if (isNaN(date.getTime())) return "Never";
    
    const seconds = Math.floor((new Date().getTime() - date.getTime()) / 1000);
    
    let interval = seconds / 31536000;
    if (interval > 1) return Math.floor(interval) + "y ago";
    interval = seconds / 2592000;
    if (interval > 1) return Math.floor(interval) + "mo ago";
    interval = seconds / 86400;
    if (interval > 1) return Math.floor(interval) + "d ago";
    interval = seconds / 3600;
    if (interval > 1) return Math.floor(interval) + "h ago";
    interval = seconds / 60;
    if (interval > 1) return Math.floor(interval) + "m ago";
    return "Just now";
  };

  let syncTime = $derived(timeAgo(repo.last_sync));

  const copyUrl = () => {
    navigator.clipboard.writeText(repo.url);
    copied = true;
    setTimeout(() => copied = false, 2000);
  };
</script>

<Card.Root 
  class="group flex flex-col justify-between transition-all duration-200 hover:shadow-lg hover:border-primary/50 bg-card/50 hover:bg-card h-full overflow-hidden"
  role="group"
  onmouseenter={() => isHovered = true}
  onmouseleave={() => isHovered = false}
>
  
  <!-- HEADER: Title Only (With Marquee Effect) -->
  <Card.Header class="pb-2 space-y-0 relative">
    <div 
        class="w-full overflow-hidden relative" 
        bind:clientWidth={outerWidth}
        style="mask-image: linear-gradient(to right, black 85%, transparent 100%); -webkit-mask-image: linear-gradient(to right, black 85%, transparent 100%);"
    >
      <div 
        class="whitespace-nowrap w-max transition-transform duration-[4000ms] ease-linear will-change-transform"
        bind:clientWidth={innerWidth}
        style:transform={isHovered && shouldScroll ? `translateX(${scrollDistance}px)` : 'translateX(0)'}
      >
        <Card.Title class="text-lg font-bold tracking-tight" title={name}>
          {name}
        </Card.Title>
      </div>
    </div>
  </Card.Header>
  
  <!-- CONTENT: Stats -->
  <Card.Content class="py-1">
    <div class="flex items-center gap-3 text-xs text-muted-foreground font-medium">
      <div class="flex items-center gap-1.5 whitespace-nowrap">
        <HardDrive size={13} class="text-primary/70" />
        <span>{sizeDisplay}</span>
      </div>
      <div class="flex items-center gap-1.5 whitespace-nowrap">
        <GitBranch size={13} class="text-primary/70" />
        <span>master</span>
      </div>
    </div>
  </Card.Content>

  <!-- FOOTER: Owner | Status | Copy -->
  <Card.Footer class="pt-3 pb-3 border-t bg-muted/10 mt-auto flex justify-between items-center gap-2">
    
    <!-- Left: Owner Chip -->
    <div class="inline-flex items-center gap-1.5 px-2 py-1 rounded-md bg-background/50 border text-[10px] text-muted-foreground font-medium transition-colors hover:bg-background hover:text-foreground cursor-default max-w-[45%]" title={`Owner: ${owner}`}>
      <User size={11} class="shrink-0" />
      <span class="truncate">{owner}</span>
    </div>

    <!-- Right: Actions Group -->
    <div class="flex items-center gap-2 shrink-0">
        
        <!-- Status Badge -->
        <Badge 
            variant={statusVariant as any} 
            class={`capitalize text-[10px] h-6 px-2 shadow-none cursor-default border whitespace-nowrap ${isSkipped ? 'bg-amber-500/15 text-amber-600 border-amber-500/20 hover:bg-amber-500/25' : ''}`}
        >
            {#if repo.status === 'syncing'}
              <span class="animate-pulse mr-1.5 h-1.5 w-1.5 rounded-full bg-blue-500 block"></span>
            {/if}
            {statusText}
        </Badge>

        <!-- Sync Time (Only shows if synced or previously synced) -->
        <div class="flex items-center gap-1 text-[10px] text-muted-foreground cursor-default shrink-0 ml-1" title={`Last Sync: ${repo.last_sync}`}>
            <Clock size={11} />
            <span>{syncTime}</span>
        </div>
    </div>

  </Card.Footer>

</Card.Root>
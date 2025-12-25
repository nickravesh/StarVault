<script lang="ts">
  import { onMount } from 'svelte';
  import { GetRepos, StartSync, AddTestRepos } from '../wailsjs/go/main/App';
  import { EventsOn } from '../wailsjs/runtime/runtime';
  import { repos, updateRepoStatus } from './stores/repoStore';
  
  import RepoCard from './lib/RepoCard.svelte';
  import { Button } from "$lib/components/ui/button";
  import { Input } from "$lib/components/ui/input";
  import { Separator } from "$lib/components/ui/separator";
  
  import { Search, RefreshCw, Database, LayoutGrid, Settings, FolderGit2, Moon, Sun, Trash2 } from "lucide-svelte";

  let isSyncing = $state(false);
  let searchTerm = $state("");
  let isDark = $state(true);

  let filteredRepos = $derived($repos.filter(r => 
    r.name.toLowerCase().includes(searchTerm.toLowerCase())
  ));

  const loadData = async () => {
    const data = await GetRepos();
    if (data) repos.set(data);
  };

  const toggleTheme = () => {
    isDark = !isDark;
    isDark ? document.documentElement.classList.add("dark") : document.documentElement.classList.remove("dark");
  };

  const handleClear = () => repos.set([]);

  onMount(() => {
    document.documentElement.classList.add("dark");
    loadData();
    EventsOn("sync:start", (data: any) => updateRepoStatus(data.name, 'syncing'));
    EventsOn("sync:success", (data: any) => updateRepoStatus(data.name, 'synced'));
    EventsOn("sync:error", (data: any) => updateRepoStatus(data.name, 'error'));
  });

  const handleSync = async () => {
    isSyncing = true;
    await StartSync();
    setTimeout(() => isSyncing = false, 1000);
  };

  const handleSeed = async () => {
    await AddTestRepos();
    await loadData();
  };
</script>

<div class="flex h-screen w-screen bg-background text-foreground font-sans overflow-hidden">
  
  <!-- SIDEBAR -->
  <aside class="w-64 border-r bg-card/30 flex flex-col hidden md:flex shrink-0">
    <!-- Header with more space -->
    <div class="h-20 flex items-center px-6 gap-3">
      <div class="h-9 w-9 bg-primary/10 text-primary rounded-xl flex items-center justify-center font-bold shadow-sm border border-primary/20">
        SV
      </div>
      <span class="font-bold text-lg tracking-tight">StarVault</span>
    </div>

    <div class="px-3 py-2 flex-1">
      <nav class="flex flex-col gap-1.5">
        <Button variant="secondary" class="justify-start w-full font-medium">
          <LayoutGrid class="mr-2.5 h-4 w-4" />
          Dashboard
        </Button>
        <Button variant="ghost" class="justify-start w-full text-muted-foreground hover:text-foreground">
          <FolderGit2 class="mr-2.5 h-4 w-4" />
          Repositories
        </Button>
        <Button variant="ghost" class="justify-start w-full text-muted-foreground hover:text-foreground">
          <Settings class="mr-2.5 h-4 w-4" />
          Settings
        </Button>
      </nav>
    </div>

    <!-- Sidebar Footer -->
    <div class="p-4 border-t bg-card/50">
      <Button variant="ghost" size="sm" class="w-full justify-start mb-4" onclick={toggleTheme}>
        {#if isDark} <Sun class="mr-2 h-4 w-4" /> Light Mode {:else} <Moon class="mr-2 h-4 w-4" /> Dark Mode {/if}
      </Button>
      <div class="bg-muted/50 border rounded-lg p-4 space-y-3">
        <div class="flex justify-between items-center text-xs font-medium">
             <span class="text-muted-foreground">Storage</span>
             <span class="bg-primary/20 text-primary px-1.5 py-0.5 rounded">25%</span>
        </div>
        <div class="h-1.5 w-full bg-secondary rounded-full overflow-hidden">
          <div class="h-full bg-primary w-[25%] rounded-full"></div>
        </div>
      </div>
    </div>
  </aside>

  <!-- MAIN CONTENT -->
  <main class="flex-1 flex flex-col min-w-0 bg-muted/5">
    
    <!-- HEADER (Increased Height to 20 / 80px) -->
    <header class="h-20 border-b flex items-center justify-between px-8 bg-background/80 backdrop-blur-md sticky top-0 z-20 shrink-0">
      <div class="flex items-center gap-4 w-full max-w-lg">
        <div class="relative w-full group">
          <Search class="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-muted-foreground group-focus-within:text-primary transition-colors" />
          <Input 
            placeholder="Search repositories..." 
            bind:value={searchTerm} 
            class="pl-10 h-10 bg-secondary/50 border-transparent focus:border-primary/50 transition-all rounded-xl" 
          />
        </div>
      </div>

      <div class="flex items-center gap-3">
        <Button variant="ghost" size="icon" onclick={handleClear} class="text-muted-foreground hover:text-red-400">
            <Trash2 class="h-4 w-4" />
        </Button>
        <div class="h-6 w-px bg-border mx-1"></div>
        <Button variant="outline" onclick={handleSeed} class="hidden sm:flex h-9 rounded-lg">
          <Database class="mr-2 h-3.5 w-3.5" />
          Seed
        </Button>
        <Button onclick={handleSync} disabled={isSyncing} class="h-9 rounded-lg bg-blue-600 hover:bg-blue-500 text-white shadow-lg shadow-blue-500/20">
          <RefreshCw class={`mr-2 h-3.5 w-3.5 ${isSyncing ? 'animate-spin' : ''}`} />
          {isSyncing ? 'Syncing...' : 'Sync All'}
        </Button>
      </div>
    </header>

    <!-- CONTENT (Native Scroll) -->
    <div class="flex-1 overflow-y-auto p-8 scroll-smooth">
      <div class="max-w-[1600px] mx-auto">
        <div class="mb-8 flex items-end justify-between">
            <div>
                <h2 class="text-3xl font-bold tracking-tight text-foreground">Your Stars</h2>
                <p class="text-muted-foreground mt-1.5 text-sm">Manage and monitor your archived repositories locally.</p>
            </div>
            <div class="text-sm px-4 py-1.5 bg-card border rounded-full font-medium shadow-sm">
                Total: <span class="ml-1 text-primary font-bold">{$repos.length}</span>
            </div>
        </div>
        
        {#if filteredRepos.length === 0}
            <div class="flex flex-col items-center justify-center h-96 text-center border-2 border-dashed border-muted rounded-2xl bg-muted/5">
                <div class="h-16 w-16 bg-secondary/80 rounded-full flex items-center justify-center mb-4">
                    <FolderGit2 class="h-8 w-8 text-muted-foreground/50" />
                </div>
                <h3 class="text-lg font-semibold">No repositories found</h3>
                <p class="text-sm text-muted-foreground mt-1 mb-6">Seed the database to get started.</p>
                {#if !searchTerm}
                    <Button onclick={handleSeed}>Generate Test Data</Button>
                {/if}
            </div>
        {:else}
            <!-- Responsive Grid -->
            <div class="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4 2xl:grid-cols-5 gap-6 pb-20">
                {#each filteredRepos as repo (repo.id + repo.name)}
                    <RepoCard {repo} />
                {/each}
            </div>
        {/if}
      </div>
    </div>
  </main>
</div>
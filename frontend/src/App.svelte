<script lang="ts">
  import { onMount } from 'svelte';
  import { GetRepos, StartSync, AddTestRepos, GetVaultStats } from '../wailsjs/go/main/App';
  import { EventsOn } from '../wailsjs/runtime/runtime';
  import { repos, updateRepoStatus } from './stores/repoStore';
  import { settings } from './stores/settingsStore'; 
  
  // View Components
  import RepoGrid from './lib/RepoGrid.svelte';
  import RepoTable from './lib/RepoTable.svelte';
  import SettingsView from './lib/SettingsView.svelte';
  import OnboardingWizard from './lib/OnboardingWizard.svelte';
  import LargeRepoModal from './lib/LargeRepoModal.svelte'; // NEW IMPORT

  // UI Components
  import { Button } from "$lib/components/ui/button";
  import { Input } from "$lib/components/ui/input";
  import { Search, RefreshCw, Database, LayoutGrid, Settings, FolderGit2, Moon, Sun, Trash2, AlertTriangle } from "lucide-svelte";

  // --- STATE ---
  let isSyncing = $state(false);
  let searchTerm = $state("");
  let isDark = $state(true);
  let currentView = $state("dashboard");
  let showWizard = $state(false); 
  let showLargeRepoModal = $state(false); // Controls Gatekeeper Modal
  
  // Vault Stats State
  let vaultStats = $state({ total_size_kb: 0, synced_size_kb: 0, percentage: 0 });

  let filteredRepos = $derived($repos.filter(r => 
    r.name.toLowerCase().includes(searchTerm.toLowerCase())
  ));

  // Count skipped repos
  let skippedRepos = $derived($repos.filter(r => r.status === 'skipped'));

  const formatSize = (kb: number) => {
    if (kb === 0) return "0 B";
    if (kb < 1024) return `${kb} KB`;
    if (kb < 1024 * 1024) return `${(kb / 1024).toFixed(1)} MB`;
    return `${(kb / (1024 * 1024)).toFixed(1)} GB`;
  };

  const loadData = async () => {
    const data = await GetRepos();
    if (data) repos.set(data);
    
    // Fetch Vault Stats (async to not block)
    const stats = await GetVaultStats();
    if (stats) vaultStats = stats;
  };

  const toggleTheme = () => {
    isDark = !isDark;
    isDark ? document.documentElement.classList.add("dark") : document.documentElement.classList.remove("dark");
  };

  const handleClear = () => repos.set([]);

  onMount(async () => {
    document.documentElement.classList.add("dark");
    
    // Check Onboarding Status
    const hasOnboarded = await settings.init();
    if (!hasOnboarded) {
        showWizard = true;
    } else {
        loadData();
    }

    // --- EVENT LISTENERS ---

    // 1. Sync Started
    EventsOn("sync:start", (data: any) => {
        console.log("🔥 Sync Started:", data);
        if (data.name !== "Fetching GitHub Stars...") {
            updateRepoStatus(data.name, 'syncing');
        }
    });

    // 2. Sync Error (FIXED: Now alerts user on system errors)
    EventsOn("sync:error", (data: any) => {
        console.error("🔥 Sync Error:", data);
        
        // If the error comes from the System or API, show an alert
        if (data.name === "System" || data.name === "GitHub API") {
            alert(`Error: ${data.msg}`);
        } else {
            // Otherwise it's a specific repo error
            updateRepoStatus(data.name, 'error');
        }
    });

    // 3. Sync Success (Individual Repo)
    EventsOn("sync:success", (data: any) => {
        updateRepoStatus(data.name, 'synced');
    });

    // 4. Metadata/List Refresh (The Grid Loader)
    EventsOn("metadata:complete", (data: any) => {
        console.log("🔥 Metadata Complete:", data);
        loadData(); // Force refresh the list from DB
    });
  });

  const handleSync = async () => {
    isSyncing = true;
    await StartSync();
    setTimeout(() => isSyncing = false, 1000);
    // Refresh stats after sync calls (timeout to let db update)
    setTimeout(loadData, 2000); 
  };
  
  const handleWizardComplete = () => {
    showWizard = false;
    // Fallback reload in case the event comes too fast or too slow
    setTimeout(loadData, 500); 
  }
</script>

<div class="flex h-screen w-screen bg-background text-foreground font-sans overflow-hidden relative">
  
  <!-- ONBOARDING OVERLAY -->
  {#if showWizard}
    <div class="absolute inset-0 z-50 bg-background/80 backdrop-blur-sm flex items-center justify-center">
        <OnboardingWizard onComplete={handleWizardComplete} />
    </div>
  {/if}

  <!-- LARGE REPO GATEKEEPER MODAL -->
  {#if showLargeRepoModal}
    <LargeRepoModal skippedRepos={skippedRepos} onClose={() => showLargeRepoModal = false} />
  {/if}

  <!-- SIDEBAR -->
  <aside class="w-64 border-r bg-card/30 flex flex-col hidden md:flex shrink-0">
    <div class="h-20 flex items-center px-6 gap-3">
      <div class="h-9 w-9 bg-primary/10 text-primary rounded-xl flex items-center justify-center font-bold shadow-sm border border-primary/20">SV</div>
      <span class="font-bold text-lg tracking-tight">StarVault</span>
    </div>

    <div class="px-3 py-2 flex-1">
      <nav class="flex flex-col gap-1.5">
        <Button variant={currentView === 'dashboard' ? 'secondary' : 'ghost'} class="justify-start w-full font-medium" onclick={() => currentView = 'dashboard'}>
          <LayoutGrid class="mr-2.5 h-4 w-4" /> Dashboard
        </Button>
        <Button variant={currentView === 'repos' ? 'secondary' : 'ghost'} class="justify-start w-full font-medium" onclick={() => currentView = 'repos'}>
          <FolderGit2 class="mr-2.5 h-4 w-4" /> Repositories
        </Button>
        <Button variant={currentView === 'settings' ? 'secondary' : 'ghost'} class="justify-start w-full font-medium" onclick={() => currentView = 'settings'}>
          <Settings class="mr-2.5 h-4 w-4" /> Settings
        </Button>
      </nav>
    </div>

    <div class="p-4 border-t bg-card/50">
      <Button variant="ghost" size="sm" class="w-full justify-start mb-4" onclick={toggleTheme}>
        {#if isDark} <Sun class="mr-2 h-4 w-4" /> Light Mode {:else} <Moon class="mr-2 h-4 w-4" /> Dark Mode {/if}
      </Button>
      
      <!-- REAL VAULT STATS -->
      <div class="bg-muted/50 border rounded-lg p-4 space-y-3">
        <div class="flex justify-between items-center text-xs font-medium">
             <span class="text-muted-foreground">Vault Size</span>
             <span class="bg-primary/20 text-primary px-1.5 py-0.5 rounded">{vaultStats.percentage}%</span>
        </div>
        <div class="h-1.5 w-full bg-secondary rounded-full overflow-hidden">
          <div class="h-full bg-primary rounded-full transition-all duration-500" style="width: {vaultStats.percentage}%"></div>
        </div>
        <div class="flex justify-between text-[10px] text-muted-foreground">
            <span>{formatSize(vaultStats.synced_size_kb)}</span>
            <span>{formatSize(vaultStats.total_size_kb)} Total</span>
        </div>
      </div>
    </div>
  </aside>

  <!-- MAIN CONTENT -->
  <main class="flex-1 flex flex-col min-w-0 bg-muted/5">
    <!-- HEADER -->
    <header class="h-20 border-b flex items-center justify-between px-8 bg-background/80 backdrop-blur-md sticky top-0 z-20 shrink-0">
      <div class="flex items-center gap-4 w-full max-w-lg">
        <div class="relative w-full group">
          <Search class="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-muted-foreground group-focus-within:text-primary transition-colors" />
          <Input placeholder="Search repositories..." bind:value={searchTerm} class="pl-10 h-10 bg-secondary/50 border-transparent focus:border-primary/50 transition-all rounded-xl" />
        </div>
      </div>
      <div class="flex items-center gap-3">
        
        <!-- REVIEW BUTTON (NEW) -->
        {#if skippedRepos.length > 0}
            <Button variant="outline" class="border-amber-500/50 text-amber-600 hover:bg-amber-500/10 gap-2" onclick={() => showLargeRepoModal = true}>
                <AlertTriangle class="h-4 w-4" /> Review ({skippedRepos.length})
            </Button>
        {/if}

        <Button variant="ghost" size="icon" onclick={handleClear} class="text-muted-foreground hover:text-red-400"><Trash2 class="h-4 w-4" /></Button>
        <div class="h-6 w-px bg-border mx-1"></div>
        <Button onclick={handleSync} disabled={isSyncing} class="h-9 rounded-lg bg-blue-600 hover:bg-blue-500 text-white shadow-lg shadow-blue-500/20">
          <RefreshCw class={`mr-2 h-3.5 w-3.5 ${isSyncing ? 'animate-spin' : ''}`} /> {isSyncing ? 'Syncing...' : 'Sync All'}
        </Button>
      </div>
    </header>

    <!-- DYNAMIC VIEW CONTENT -->
    <div class="flex-1 overflow-y-auto p-8 scroll-smooth">
      <div class="max-w-[1600px] mx-auto">
        <div class="mb-8 flex items-end justify-between">
            <div>
                <h2 class="text-3xl font-bold tracking-tight text-foreground capitalize">{currentView === 'repos' ? 'Repository List' : currentView}</h2>
                <p class="text-muted-foreground mt-1.5 text-sm">
                    {#if currentView === 'dashboard'} Your visual overview of archived repositories.
                    {:else if currentView === 'repos'} Manage your local repository clones.
                    {:else} Configure your StarVault preferences.
                    {/if}
                </p>
            </div>
            {#if currentView !== 'settings'}
                <div class="text-sm px-4 py-1.5 bg-card border rounded-full font-medium shadow-sm">
                    Total: <span class="ml-1 text-primary font-bold">{$repos.length}</span>
                </div>
            {/if}
        </div>

        {#if currentView === 'settings'}
             <SettingsView />
        {:else if filteredRepos.length === 0}
             <div class="flex flex-col items-center justify-center h-96 text-center border-2 border-dashed border-muted rounded-2xl bg-muted/5">
                <div class="h-16 w-16 bg-secondary/80 rounded-full flex items-center justify-center mb-4"><FolderGit2 class="h-8 w-8 text-muted-foreground/50" /></div>
                <h3 class="text-lg font-semibold">No repositories found</h3>
                <p class="text-sm text-muted-foreground mt-1 mb-6">Seed the database or configure GitHub in Settings.</p>
            </div>
        {:else if currentView === 'dashboard'}
            <RepoGrid repos={filteredRepos} />
        {:else if currentView === 'repos'}
            <RepoTable repos={filteredRepos} />
        {/if}

      </div>
    </div>
  </main>
</div>
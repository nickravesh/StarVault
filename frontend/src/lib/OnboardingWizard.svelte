<script lang="ts">
  import { settings } from '../stores/settingsStore';
  import { SelectDirectory, CompleteOnboarding } from '../../wailsjs/go/main/App';
  
  import { Button } from "$lib/components/ui/button";
  import { Input } from "$lib/components/ui/input";
  import { Label } from "$lib/components/ui/label";
  import { Slider } from "$lib/components/ui/slider";
  import * as Card from "$lib/components/ui/card";
  import { Folder, User, Zap, CheckCircle2, ArrowRight, ArrowLeft, Rocket } from "lucide-svelte";

  let { onComplete }: { onComplete: () => void } = $props();

  let step = $state(1);
  let localSettings = $state({ ...$settings });

  // Handle Folder Selection
  const handleBrowse = async () => {
    const path = await SelectDirectory();
    if (path) localSettings.root_path = path;
  };

  const nextStep = () => { if (step < 5) step++; };
  const prevStep = () => { if (step > 1) step--; };

  const finishSetup = async () => {
    // Save everything to backend
    await CompleteOnboarding(localSettings);
    // Sync local store
    settings.updateLocal(localSettings);
    // Notify App.svelte
    onComplete();
  };

  // Performance Text Logic
  let perfColor = $derived(localSettings.max_workers < 4 ? "text-green-500" : localSettings.max_workers < 9 ? "text-yellow-500" : "text-red-500");
  let perfText = $derived(localSettings.max_workers < 4 ? "Background Mode (Low Usage)" : localSettings.max_workers < 9 ? "Balanced Mode" : "Turbo Mode (High Usage)");
</script>

<div class="w-[500px] animate-in zoom-in-95 duration-300">
  <Card.Root class="border-2 shadow-2xl">
    
    <!-- STEP 1: WELCOME -->
    {#if step === 1}
      <div class="p-8 text-center space-y-6">
        <div class="h-16 w-16 bg-primary/10 text-primary rounded-2xl flex items-center justify-center mx-auto mb-4">
            <span class="font-bold text-2xl">SV</span>
        </div>
        <div>
            <h2 class="text-2xl font-bold tracking-tight">Welcome to StarVault</h2>
            <p class="text-muted-foreground mt-2">Let's configure your local fortress for GitHub repositories.</p>
        </div>
        <Button size="lg" class="w-full mt-4" onclick={nextStep}>Get Started <ArrowRight class="ml-2 h-4 w-4"/></Button>
      </div>
    {/if}

    <!-- STEP 2: STORAGE -->
    {#if step === 2}
      <Card.Header>
        <Card.Title>Where should we store files?</Card.Title>
        <Card.Description>Select a local folder to clone your repositories.</Card.Description>
      </Card.Header>
      <Card.Content class="space-y-4 pt-4">
        <div class="grid w-full items-center gap-2">
            <Label>Vault Location</Label>
            <div class="flex w-full items-center gap-2">
                <Input value={localSettings.root_path} readonly placeholder="Select a folder..." />
                <Button variant="secondary" onclick={handleBrowse}><Folder class="h-4 w-4"/></Button>
            </div>
        </div>
      </Card.Content>
      <Card.Footer class="justify-between">
        <Button variant="ghost" onclick={prevStep}>Back</Button>
        <Button onclick={nextStep} disabled={!localSettings.root_path}>Next</Button>
      </Card.Footer>
    {/if}

    <!-- STEP 3: SOURCE (GITHUB) -->
    {#if step === 3}
      <Card.Header>
        <Card.Title>Connect GitHub</Card.Title>
        <Card.Description>Which account's stars should we archive?</Card.Description>
      </Card.Header>
      <Card.Content class="space-y-4 pt-4">
        <div class="space-y-2">
            <Label>GitHub Username</Label>
            <Input bind:value={localSettings.github_username} placeholder="e.g. torvalds" />
        </div>
        <div class="space-y-2">
            <Label>Personal Access Token (Optional)</Label>
            <Input type="password" bind:value={localSettings.github_token} placeholder="ghp_..." />
            <p class="text-[10px] text-muted-foreground">Required for private repos and higher API limits.</p>
        </div>
      </Card.Content>
      <Card.Footer class="justify-between">
        <Button variant="ghost" onclick={prevStep}>Back</Button>
        <Button onclick={nextStep} disabled={!localSettings.github_username}>Next</Button>
      </Card.Footer>
    {/if}

    <!-- STEP 4: PERFORMANCE -->
    {#if step === 4}
      <Card.Header>
        <Card.Title>System Impact</Card.Title>
        <Card.Description>How many simultaneous downloads allowed?</Card.Description>
      </Card.Header>
      <Card.Content class="space-y-6 pt-6">
        <div class="text-center space-y-1">
            <span class={`text-lg font-bold ${perfColor}`}>{localSettings.max_workers} Workers</span>
            <p class="text-sm text-muted-foreground">{perfText}</p>
        </div>
        <Slider 
            type="multiple"
            value={[localSettings.max_workers]} 
            min={1} 
            max={20} 
            step={1} 
            onValueChange={(v: number[]) => localSettings.max_workers = v[0]}
        />
      </Card.Content>
      <Card.Footer class="justify-between">
        <Button variant="ghost" onclick={prevStep}>Back</Button>
        <Button onclick={nextStep}>Next</Button>
      </Card.Footer>
    {/if}

    <!-- STEP 5: FINISH -->
    {#if step === 5}
      <div class="p-8 text-center space-y-6">
        <div class="h-16 w-16 bg-green-500/10 text-green-500 rounded-full flex items-center justify-center mx-auto mb-4">
            <CheckCircle2 class="h-8 w-8" />
        </div>
        <div>
            <h2 class="text-2xl font-bold tracking-tight">All Systems Go</h2>
            <p class="text-muted-foreground mt-2">Configuration saved. We are ready to fetch your stars.</p>
        </div>
        <Button size="lg" class="w-full mt-4 bg-green-600 hover:bg-green-700 text-white" onclick={finishSetup}>
            <Rocket class="mr-2 h-4 w-4"/> Launch StarVault
        </Button>
      </div>
    {/if}

    <!-- Progress Indicator -->
    <div class="flex justify-center gap-2 pb-6">
        {#each [1,2,3,4,5] as i}
            <div class={`h-1.5 w-1.5 rounded-full transition-all ${step === i ? 'bg-primary w-4' : 'bg-muted'}`}></div>
        {/each}
    </div>

  </Card.Root>
</div>
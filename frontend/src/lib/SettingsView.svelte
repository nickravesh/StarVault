<script lang="ts">
  import { onMount } from 'svelte';
  import { settings } from '../stores/settingsStore';
  import { SelectDirectory } from '../../wailsjs/go/main/App';
  
  // UI Components
  import { Button } from "$lib/components/ui/button";
  import { Input } from "$lib/components/ui/input";
  import { Label } from "$lib/components/ui/label";
  import { Switch } from "$lib/components/ui/switch";
  import { Separator } from "$lib/components/ui/separator";
  import * as Card from "$lib/components/ui/card";
  import { Folder, Key, Cpu, Zap, Save, HardDrive } from "lucide-svelte";

  // Open Native Folder Picker
  const handleBrowse = async () => {
    const path = await SelectDirectory();
    if (path) settings.setKey('root_path', path);
  };
  
  // Load settings when this view opens
  onMount(() => {
    settings.init();
  });
</script>

<div class="max-w-3xl mx-auto pb-20 animate-in fade-in duration-500">
  
  <!-- SECTION 1: STORAGE -->
  <Card.Root class="mb-6 bg-card/50">
    <Card.Header>
      <Card.Title class="flex items-center gap-2 text-lg">
        <Folder class="h-5 w-5 text-primary" /> Storage
      </Card.Title>
      <Card.Description>Where your repositories will be cloned locally.</Card.Description>
    </Card.Header>
    <Card.Content class="space-y-4">
      <div class="grid w-full items-center gap-2">
        <Label>Root Directory</Label>
        <div class="flex w-full items-center gap-2">
          <Input 
            value={$settings.root_path} 
            readonly 
            class="bg-muted font-mono text-sm cursor-default" 
            placeholder="No directory selected..." 
          />
          <Button variant="secondary" onclick={handleBrowse}>Browse</Button>
        </div>
        <p class="text-[0.8rem] text-muted-foreground">
            Repositories will be stored as <span class="font-mono text-xs bg-muted px-1 rounded">root/owner/repo</span>
        </p>
      </div>
    </Card.Content>
  </Card.Root>

  <!-- SECTION 2: GITHUB -->
  <Card.Root class="mb-6 bg-card/50">
    <Card.Header>
      <Card.Title class="flex items-center gap-2 text-lg">
        <Key class="h-5 w-5 text-primary" /> GitHub Access
      </Card.Title>
      <Card.Description>Credentials to access private repos and increase API limits.</Card.Description>
    </Card.Header>
    <Card.Content>
      <div class="grid w-full items-center gap-2">
        <Label>Personal Access Token (PAT)</Label>
        <Input 
          type="password" 
          value={$settings.github_token} 
          placeholder="ghp_xxxxxxxxxxxx"
          oninput={(e) => settings.setKey('github_token', e.currentTarget.value)}
        />
        <p class="text-[0.8rem] text-muted-foreground">
           Optional for public repos, but recommended.
        </p>
      </div>
    </Card.Content>
  </Card.Root>

  <!-- SECTION 3: PERFORMANCE -->
  <Card.Root class="mb-6 bg-card/50">
    <Card.Header>
      <Card.Title class="flex items-center gap-2 text-lg">
        <Cpu class="h-5 w-5 text-primary" /> Performance
      </Card.Title>
    </Card.Header>
    <Card.Content class="space-y-6">
      
      <!-- Max Workers -->
      <div class="flex items-center justify-between">
        <div class="space-y-0.5">
            <Label class="text-base">Concurrency Limit</Label>
            <p class="text-sm text-muted-foreground">Max simultaneous clones ({$settings.max_workers})</p>
        </div>
        <div class="w-[100px]">
            <Input 
                type="number" 
                min="1" max="20" 
                value={$settings.max_workers}
                oninput={(e) => settings.setKey('max_workers', parseInt(e.currentTarget.value))}
            />
        </div>
      </div>

      <!-- Size Limit (NEW) -->
      <div class="flex items-center justify-between">
        <div class="space-y-0.5">
            <Label class="text-base flex items-center gap-2">Large Repo Limit <HardDrive size={14} class="text-muted-foreground"/></Label>
            <p class="text-sm text-muted-foreground">Auto-skip repos larger than (MB)</p>
        </div>
        <div class="w-[100px]">
            <Input 
                type="number" 
                min="0" 
                value={$settings.max_auto_download_size}
                oninput={(e) => settings.setKey('max_auto_download_size', parseInt(e.currentTarget.value))}
            />
        </div>
      </div>
      
      <Separator />

      <!-- Auto Sync -->
      <div class="flex items-center justify-between">
        <div class="space-y-0.5">
            <Label class="text-base flex items-center gap-2">Auto-Sync <Zap size={14} class="text-yellow-500 fill-yellow-500" /></Label>
            <p class="text-sm text-muted-foreground">Automatically sync when app starts</p>
        </div>
        <Switch 
            checked={$settings.auto_sync}
            onCheckedChange={(v) => settings.setKey('auto_sync', v)}
        />
      </div>

    </Card.Content>
  </Card.Root>

</div>
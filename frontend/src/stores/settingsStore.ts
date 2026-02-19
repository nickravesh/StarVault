import { writable } from 'svelte/store';
import { GetSettings, UpdateSettings } from '../../wailsjs/go/main/App';

export interface Settings {
    root_path: string;
    github_token: string;
    github_username: string; // New
    max_workers: number;
    auto_sync: boolean;
    max_auto_download_size: number; // New: Limit in MB
    theme: string;
    has_onboarded: boolean;  // New
}

function createSettingsStore() {
    // Default state to prevent UI errors before loading
    const { subscribe, set, update } = writable<Settings>({
        root_path: "",
        github_token: "",
        github_username: "",
        max_workers: 5,
        auto_sync: false,
        max_auto_download_size: 50,
        theme: "dark",
        has_onboarded: false
    });

    return {
        subscribe,
        
        // 1. Load from Backend (JSON)
        init: async () => {
            try {
                const data = await GetSettings();
                set(data);
                return data.has_onboarded; // Return status for App.svelte logic
            } catch (e) {
                console.error("Failed to load settings:", e);
                return false;
            }
        },

        // 2. Update specific key -> Save entire JSON
        setKey: async (key: keyof Settings, value: any) => {
            update(current => {
                const newState = { ...current, [key]: value };
                // Send the WHOLE object to Go to be saved
                UpdateSettings(newState);
                return newState;
            });
        },
        
        // Helper to get current value synchronously
        updateLocal: (s: Settings) => set(s)
    };
}

export const settings = createSettingsStore();
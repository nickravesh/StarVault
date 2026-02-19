import { writable } from 'svelte/store';
import { GetSettings, UpdateSettings } from '../../wailsjs/go/main/App';

export interface Settings {
    root_path: string;
    github_token: string;
    github_username: string; // New
    max_workers: number;
    auto_sync: boolean;
    theme: string;
    has_onboarded: boolean;  // New
}

function createSettingsStore() {
    const { subscribe, set, update } = writable<Settings>({
        root_path: "",
        github_token: "",
        github_username: "",
        max_workers: 5,
        auto_sync: false,
        theme: "dark",
        has_onboarded: false
    });

    return {
        subscribe,
        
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

        setKey: async (key: keyof Settings, value: any) => {
            update(current => {
                const newState = { ...current, [key]: value };
                UpdateSettings(newState);
                return newState;
            });
        },
        
        // Helper to get current value synchronously
        updateLocal: (s: Settings) => set(s)
    };
}

export const settings = createSettingsStore();
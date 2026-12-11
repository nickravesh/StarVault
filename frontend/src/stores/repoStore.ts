import { writable } from 'svelte/store';

export interface Repo {
    id: number;
    name: string;
    url: string;
    local_path: string;
    status: string; // 'pending' | 'syncing' | 'synced' | 'error' | 'skipped'
    size_kb: number;
    last_sync: string; // New field from DB
}

// The main store holding the list of repos
export const repos = writable<Repo[]>([]);

// Helper to update a single repo's status when an event comes in
export const updateRepoStatus = (name: string, status: string) => {
    repos.update(all => {
        return all.map(r => {
            if (r.name === name) {
                // If status changes to synced, update the timestamp locally for instant feedback
                const newTime = status === 'synced' ? new Date().toISOString() : r.last_sync;
                return { ...r, status: status, last_sync: newTime };
            }
            return r;
        });
    });
};
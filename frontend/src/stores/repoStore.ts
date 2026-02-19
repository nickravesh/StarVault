import { writable } from 'svelte/store';

export interface Repo {
    id: number;
    name: string;
    url: string;
    local_path: string;
    status: string; // 'pending' | 'syncing' | 'synced' | 'error'
    size_kb: number;
}

// The main store holding the list of repos
export const repos = writable<Repo[]>([]);

// Helper to update a single repo's status when an event comes in
export const updateRepoStatus = (name: string, status: string) => {
    repos.update(all => {
        return all.map(r => {
            if (r.name === name) {
                return { ...r, status: status };
            }
            return r;
        });
    });
};
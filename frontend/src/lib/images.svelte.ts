import { SvelteSet } from "svelte/reactivity";

/** showImages holds the repos whose READMEs may load images from other
 * servers, until StarVault quits. */
export const showImages = new SvelteSet<number>();

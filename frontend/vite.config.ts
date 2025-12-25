import { defineConfig } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import tailwindcss from '@tailwindcss/vite';
import * as path from "path";

export default defineConfig({
  plugins: [
    tailwindcss(), // <--- The new Tailwind 4 Plugin
    svelte()
  ],
  resolve: {
    alias: {
      $lib: path.resolve("./src/lib"),
    },
  },
});
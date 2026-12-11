import { defineConfig } from "vite";
import { svelte } from "@sveltejs/vite-plugin-svelte";
import tailwindcss from "@tailwindcss/vite";
import wails from "@wailsio/runtime/plugins/vite";
import * as path from "node:path";

export default defineConfig({
  server: {
    host: "127.0.0.1",
    port: Number(process.env.WAILS_VITE_PORT) || 9245,
    strictPort: true,
  },
  plugins: [tailwindcss(), svelte(), wails("./bindings")],
  resolve: {
    alias: {
      $lib: path.resolve(import.meta.dirname, "./src/lib"),
      $bindings: path.resolve(import.meta.dirname, "./bindings"),
    },
  },
});

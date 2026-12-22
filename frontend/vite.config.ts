import { defineConfig, type Plugin } from "vite";
import { svelte } from "@sveltejs/vite-plugin-svelte";
import tailwindcss from "@tailwindcss/vite";
import wails from "@wailsio/runtime/plugins/vite";
import * as path from "node:path";

// What the built page may load: its own files, the app's calls, and GitHub's
// profile pictures. The app's address is named because 'self' doesn't match
// a custom scheme in WebKit. Development pages need Vite's own scripts.
const app = "'self' wails: http://wails.localhost";
const policy = [
  "default-src 'none'",
  `script-src ${app}`,
  `style-src ${app} 'unsafe-inline'`,
  `img-src ${app} data: https://avatars.githubusercontent.com`,
  `font-src ${app} data:`,
  `connect-src ${app}`,
  `frame-src ${app}`,
  "base-uri 'none'",
  "form-action 'none'",
].join("; ");

const contentPolicy: Plugin = {
  name: "content-policy",
  apply: "build",
  transformIndexHtml: () => [{ tag: "meta", attrs: { "http-equiv": "Content-Security-Policy", content: policy }, injectTo: "head-prepend" }],
};

export default defineConfig({
  server: {
    host: "127.0.0.1",
    port: Number(process.env.WAILS_VITE_PORT) || 9245,
    strictPort: true,
  },
  plugins: [tailwindcss(), svelte(), wails("./bindings"), contentPolicy],
  resolve: {
    alias: {
      $lib: path.resolve(import.meta.dirname, "./src/lib"),
      $bindings: path.resolve(import.meta.dirname, "./bindings"),
    },
  },
});

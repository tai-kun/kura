import cloudflare from "@cloudflare/oxlint-config/vite-plus";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite-plus";

const wailsRuntimeHtmlPlugin = {
  name: "kura-wails-runtime-script",
  transformIndexHtml: {
    order: "post" as const,
    handler(html: string) {
      return html.replace(
        '<script src="/theme-init.js"></script>',
        '<script src="/theme-init.js"></script>\n    <script type="module" src="/wails/runtime.js"></script>',
      );
    },
  },
};

export default defineConfig({
  plugins: [react(), wailsRuntimeHtmlPlugin],
  build: {
    outDir: "dist",
    emptyOutDir: true,
  },
  fmt: {
    semi: true,
    singleQuote: false,
    tabWidth: 2,
    printWidth: 100,
    trailingComma: "all",
    endOfLine: "lf",
    ignorePatterns: ["dist/**", "node_modules/**"],
  },
  lint: {
    extends: [cloudflare],
    env: {
      ...cloudflare.env,
      browser: true,
      node: true,
    },
    rules: {
      "no-restricted-imports": [
        "error",
        {
          paths: [
            {
              name: "react",
              importNames: ["useEffect", "useLayoutEffect"],
              message:
                "useEffect is forbidden in Kura. Use React 19 use(), Suspense, useSyncExternalStore, or event handlers instead.",
            },
          ],
        },
      ],
    },
    ignorePatterns: [...(cloudflare.ignorePatterns ?? []), "dist/**", "node_modules/**"],
  },
  test: {
    environment: "happy-dom",
    globals: false,
  },
});

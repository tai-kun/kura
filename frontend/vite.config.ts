import cloudflare from "@cloudflare/oxlint-config/vite-plus";
import solid from "@solidjs/vite-plugin";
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
  plugins: [solid(), wailsRuntimeHtmlPlugin],
  optimizeDeps: {
    exclude: ["@ui-sdk/core"],
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    assetsInlineLimit: (filePath) => {
      if (/\.(woff2?|ttf|otf|eot)(\?.*)?$/i.test(filePath)) {
        return false;
      }
      return undefined;
    },
  },
  fmt: {
    semi: true,
    singleQuote: false,
    tabWidth: 2,
    printWidth: 100,
    trailingComma: "all",
    endOfLine: "lf",
    ignorePatterns: ["dist/**", "node_modules/**", ".mutator/**"],
  },
  lint: {
    extends: [cloudflare],
    env: {
      ...cloudflare.env,
      browser: true,
      node: true,
    },
    rules: {
      "react/no-unknown-property": "off",
      "react/immutability": "off",
      "react/rules-of-hooks": "off",
      "react/exhaustive-deps": "off",
      "react/jsx-key": "off",
      "react/no-children-prop": "off",
      "react/react-in-jsx-scope": "off",
    },
    ignorePatterns: [
      ...(cloudflare.ignorePatterns ?? []),
      "dist/**",
      "node_modules/**",
      ".mutator/**",
    ],
  },
  test: {
    environment: "happy-dom",
    globals: false,
  },
});

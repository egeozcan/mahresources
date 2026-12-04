import { defineConfig } from 'vite';

const TEMPLATE_TAB = /\[ \t\n/g;

/**
 * The y11n packages load as lazy chunks of their own: image comparison (ADR 0012) and the
 * spreadsheet block (ADR 0013). A lazy chunk must not import a main-bundle module (a shared
 * static import re-runs main.js), so the build fails if a package's chunk holds anything but
 * the package, reaches any other chunk, or is reachable statically from main.js. Runs before
 * the template-tab rewrite below. That rewrite keeps the template's cooked value, but the image
 * comparison chunk has no Lit template to rewrite and stays held to not containing the
 * pattern; the spreadsheet's standalone entry bundles Lit, whose template the rewrite exists
 * for, so its chunk may contain it.
 */
function checkLazyPackageChunk(pkg, { allowTemplateTab = false } = {}) {
  const marker = `/node_modules/${pkg}/`;
  return {
    name: `check-lazy-chunk:${pkg}`,
    generateBundle(_options, bundle) {
      const chunks = Object.values(bundle).filter((o) => o.type === 'chunk');
      const own = chunks.filter((c) => Object.keys(c.modules).some((id) => id.includes(marker)));
      if (own.length !== 1) this.error(`expected exactly one ${pkg} chunk, found ${own.length}`);
      const chunk = own[0];
      if (chunk.isEntry) this.error(`${pkg} must not be part of the entry chunk`);
      const foreign = Object.keys(chunk.modules).filter((id) => !id.includes(marker));
      if (foreign.length > 0) this.error(`the ${pkg} chunk contains other modules: ${foreign.join(', ')}`);
      if (chunk.imports.length > 0 || chunk.dynamicImports.length > 0) {
        this.error(`the ${pkg} chunk imports other chunks: ${[...chunk.imports, ...chunk.dynamicImports].join(', ')}`);
      }
      if (!allowTemplateTab && TEMPLATE_TAB.test(chunk.code)) this.error(`the template-tab rewrite would change the ${pkg} chunk`);
      TEMPLATE_TAB.lastIndex = 0;
      // No static path from the entry reaches the package
      const entry = chunks.find((c) => c.isEntry);
      const seen = new Set();
      const walk = (name) => {
        if (seen.has(name)) return;
        seen.add(name);
        if (name === chunk.fileName) this.error(`main.js reaches the ${pkg} chunk through a static import`);
        const c = bundle[name];
        if (c && c.type === 'chunk') for (const dep of c.imports) walk(dep);
      };
      if (entry) walk(entry.fileName);
    },
  };
}

export default defineConfig({
  plugins: [checkLazyPackageChunk('y11n-image-compare'), checkLazyPackageChunk('y11n-spreadsheet', { allowTemplateTab: true }), {
    name: 'escape-trailing-template-tab',
    generateBundle(_options, bundle) {
      for (const output of Object.values(bundle)) {
        if (output.type !== 'chunk') continue;
        // Lit's SPACE_CHAR template includes a literal tab at the end of this line.
        // Keep the same cooked template value while avoiding trailing whitespace in the bundle.
        output.code = output.code.replace(/\[ \t\n/g, '[ \\t\n');
      }
    },
  }],
  test: {
    include: ['src/**/*.test.ts'],
    exclude: ['e2e/**', 'node_modules/**'],
  },
  publicDir: false,
  base: '/public/dist/',
  build: {
    outDir: 'public/dist',
    emptyOutDir: true,
    // public/dist/.vite/manifest.json names the hashed chunks (E2E finds the y11n chunk there)
    manifest: true,
    rollupOptions: {
      input: 'src/main.js',
      output: {
        // Keep entry name stable for hardcoded template references
        entryFileNames: 'main.js',
        // Content hashes on dynamic chunks for cache busting
        chunkFileNames: 'assets/[name]-[hash].js',
        assetFileNames: 'assets/[name]-[hash][extname]',
        manualChunks(id) {
          if (id.includes('/diff/')) return 'diff';
          if (id.includes('mrqlEditor')) return 'mrql';
        },
      },
    },
  },
});

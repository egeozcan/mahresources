import { defineConfig } from 'vite';

const TEMPLATE_TAB = /\[ \t\n/g;

/**
 * The image comparison (ADR 0012) loads as its own chunk. A lazy chunk must not import a
 * main-bundle module (a shared static import re-runs main.js), so the build fails if the
 * y11n chunk holds anything but the package, reaches any other chunk, or contains the
 * template-tab pattern the rewrite below would touch. Runs before that rewrite.
 */
const checkImageCompareChunk = {
  name: 'check-image-compare-chunk',
  generateBundle(_options, bundle) {
    const chunks = Object.values(bundle).filter((o) => o.type === 'chunk');
    const y11n = chunks.filter((c) => Object.keys(c.modules).some((id) => id.includes('/node_modules/y11n-image-compare/')));
    if (y11n.length !== 1) this.error(`expected exactly one y11n-image-compare chunk, found ${y11n.length}`);
    const chunk = y11n[0];
    if (chunk.isEntry) this.error('y11n-image-compare must not be part of the entry chunk');
    const foreign = Object.keys(chunk.modules).filter((id) => !id.includes('/node_modules/y11n-image-compare/'));
    if (foreign.length > 0) this.error(`the y11n chunk contains other modules: ${foreign.join(', ')}`);
    if (chunk.imports.length > 0 || chunk.dynamicImports.length > 0) {
      this.error(`the y11n chunk imports other chunks: ${[...chunk.imports, ...chunk.dynamicImports].join(', ')}`);
    }
    if (TEMPLATE_TAB.test(chunk.code)) this.error('the template-tab rewrite would change the y11n chunk');
    TEMPLATE_TAB.lastIndex = 0;
    // No static path from the entry reaches the package
    const entry = chunks.find((c) => c.isEntry);
    const seen = new Set();
    const walk = (name) => {
      if (seen.has(name)) return;
      seen.add(name);
      if (name === chunk.fileName) this.error('main.js reaches the y11n chunk through a static import');
      const c = bundle[name];
      if (c && c.type === 'chunk') for (const dep of c.imports) walk(dep);
    };
    if (entry) walk(entry.fileName);
  },
};

export default defineConfig({
  plugins: [checkImageCompareChunk, {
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

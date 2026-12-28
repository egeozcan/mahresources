// Strict asset loader for plugin-defined metadata editors.
// Scripts (.js) and stylesheets (.css) must come strictly from the owning
// plugin's /plugins/<pluginName>/public/ directory on the same origin.

const scriptLoads = new Map<string, Promise<void>>();
const styleLoads = new Map<string, Promise<void>>();

function validateAssetUrl(
  editorType: string,
  source: string,
  ext: '.js' | '.css',
): URL {
  const pluginName = /^plugin:([a-zA-Z0-9_-]+):/.exec(editorType)?.[1];
  const prefix = `/plugins/${pluginName}/public/`;
  if (
    !pluginName ||
    typeof source !== 'string' ||
    source.length === 0 ||
    source.includes('\\') ||
    source.includes('..') ||
    !source.startsWith(prefix)
  ) {
    throw new Error(`Invalid plugin meta editor asset: ${String(source)}`);
  }
  const url = new URL(source, window.location.origin);
  if (
    url.origin !== window.location.origin ||
    !url.pathname.startsWith(prefix) ||
    !url.pathname.endsWith(ext) ||
    url.pathname.includes('..') ||
    url.search ||
    url.hash
  ) {
    throw new Error(`Invalid plugin meta editor asset: ${source}`);
  }
  return url;
}

function loadStyle(url: URL): Promise<void> {
  const existing = styleLoads.get(url.href);
  if (existing) return existing;

  const promise = new Promise<void>((resolve, reject) => {
    const link = document.createElement('link');
    link.rel = 'stylesheet';
    link.href = url.href;
    link.onload = () => resolve();
    link.onerror = () => {
      link.remove();
      styleLoads.delete(url.href);
      reject(new Error(`Unable to load plugin meta editor stylesheet: ${url.pathname}`));
    };
    document.head.append(link);
  });
  styleLoads.set(url.href, promise);
  return promise;
}

function loadScript(url: URL): Promise<void> {
  const existing = scriptLoads.get(url.href);
  if (existing) return existing;

  const promise = new Promise<void>((resolve, reject) => {
    const script = document.createElement('script');
    script.src = url.href;
    script.onload = () => resolve();
    script.onerror = () => {
      script.remove();
      scriptLoads.delete(url.href);
      reject(new Error(`Unable to load plugin meta editor script: ${url.pathname}`));
    };
    document.head.append(script);
  });
  scriptLoads.set(url.href, promise);
  return promise;
}

/**
 * Loads validated stylesheets (in parallel) and scripts (sequentially in
 * declared order) for a plugin metadata editor before its markup mounts.
 */
export async function loadPluginEditorAssets(
  editorType: string,
  scripts: readonly string[] = [],
  styles: readonly string[] = [],
): Promise<void> {
  const validatedStyles = styles.map((s) => validateAssetUrl(editorType, s, '.css'));
  const validatedScripts = scripts.map((s) => validateAssetUrl(editorType, s, '.js'));

  if (validatedStyles.length > 0) {
    await Promise.all(validatedStyles.map((u) => loadStyle(u)));
  }
  for (const scriptUrl of validatedScripts) {
    await loadScript(scriptUrl);
  }
}

export function resetPluginEditorAssetsForTests(): void {
  scriptLoads.clear();
  styleLoads.clear();
}

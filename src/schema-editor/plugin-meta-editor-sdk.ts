import type { JSONSchema } from './schema-core';

export interface MetaEditorChangedFlags {
  value: boolean;
  meta: boolean;
  required: boolean;
  concrete: boolean;
}

export interface MetaEditorMountContext {
  value: unknown;
  schema: JSONSchema | null;
  fieldPath: string;
  fieldLabel: string;
  required: boolean;
  concrete: boolean;
  readOnly: boolean;
  entityType: string;
  entityId: number;
  categoryId: number;
  meta: Record<string, unknown>;
  mode: 'schema' | 'free' | 'preview';
  fieldId: string;
  labelId: string;
  descriptionId: string;
  errorId: string;
  editorId: string;
  setValue: (nextValue: unknown) => void;
  setError: (message: string | null) => void;
  requestRawFallback: () => void;
}

export interface MetaEditorUpdateContext extends MetaEditorMountContext {
  changed: MetaEditorChangedFlags;
}

export interface MetaEditorInstance {
  update?: (nextCtx: MetaEditorUpdateContext) => void;
  validate?: (currentValue: unknown, ctx: MetaEditorMountContext) => string | null | undefined | void;
  focus?: () => void;
  destroy?: () => void;
}

export interface MetaEditorController {
  mount: (root: HTMLElement, ctx: MetaEditorMountContext) => MetaEditorInstance | void;
}

export interface MahMetaEditorsAPI {
  register: (fullType: string, controller: MetaEditorController) => void;
  get: (fullType: string) => MetaEditorController | undefined;
  unregister: (fullType: string) => void;
}

const controllers = new Map<string, MetaEditorController>();

export const mahMetaEditorsSDK: MahMetaEditorsAPI = {
  register(fullType: string, controller: MetaEditorController) {
    if (typeof fullType !== 'string' || !fullType.startsWith('plugin:')) {
      throw new Error(`Invalid plugin meta editor type: ${String(fullType)}`);
    }
    if (!controller || typeof controller.mount !== 'function') {
      throw new Error(`Meta editor controller for ${fullType} must provide a mount(root, ctx) function`);
    }
    controllers.set(fullType, controller);
  },

  get(fullType: string): MetaEditorController | undefined {
    return controllers.get(fullType);
  },

  unregister(fullType: string): void {
    controllers.delete(fullType);
  },
};

export function initMahMetaEditorsSDK(): MahMetaEditorsAPI {
  if (typeof window !== 'undefined' && !window.MahMetaEditors) {
    window.MahMetaEditors = mahMetaEditorsSDK;
  }
  return mahMetaEditorsSDK;
}

declare global {
  interface Window {
    MahMetaEditors?: MahMetaEditorsAPI;
  }
}

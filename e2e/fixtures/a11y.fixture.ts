import { test as base, request as playwrightRequest } from '@playwright/test';
import { ApiClient } from '../helpers/api-client';
import { expectNoViolations, expectComponentNoViolations, A11yCheckOptions } from '../helpers/accessibility/axe-helper';
import { A11yTestData } from '../helpers/accessibility/a11y-config';
import {
  ServerInfo,
  startServer,
  stopServer,
} from './server-manager';

/**
 * Cache for test data to avoid recreating for each test
 * This is shared across tests in the same worker
 */
let cachedTestData: (A11yTestData & { cleanup: () => Promise<void> }) | null = null;
let setupPromise: Promise<A11yTestData & { cleanup: () => Promise<void> }> | null = null;

/**
 * Extended fixtures for accessibility testing
 */
type A11yFixtures = {
  apiClient: ApiClient;
  a11yTestData: A11yTestData;
  checkA11y: (options?: A11yCheckOptions) => Promise<void>;
  checkComponentA11y: (selector: string, options?: Omit<A11yCheckOptions, 'include'>) => Promise<void>;
};

type A11yWorkerFixtures = {
  workerServer: ServerInfo;
};

/**
 * Create test data using the Playwright request context
 */
async function createTestData(baseURL: string): Promise<A11yTestData & { cleanup: () => Promise<void> }> {
  // Create a fresh request context for setup
  const requestContext = await playwrightRequest.newContext({
    baseURL,
  });

  const client = new ApiClient(requestContext, baseURL);
  const createdIds: Partial<Record<string, number>> = {};

  // Use a unique suffix to avoid conflicts when running in parallel workers
  const uniqueSuffix = `${Date.now()}-${Math.random().toString(36).substring(2, 8)}`;

  // Create test entities in dependency order
  // 1. Category (needed for groups)
  const category = await client.createCategory(
    `A11y Test Category ${uniqueSuffix}`,
    'Category for accessibility tests'
  );
  createdIds.categoryId = category.ID;

  // 1b. Resource Category — the resource-side twin of Category, and the carrier
  // whose /resourceCategory/new and /resourceCategory/edit pages the 2026-07-29
  // UI bug hunt reworked (findings 17/93, 19/101, 108, 154) without either page
  // ever entering this sweep.
  const resourceCategory = await client.createResourceCategory(
    `A11y Test Resource Category ${uniqueSuffix}`,
    'Resource category for accessibility tests'
  );
  createdIds.resourceCategoryId = resourceCategory.ID;

  // 2. Tag
  const tag = await client.createTag(
    `a11y-test-tag-${uniqueSuffix}`,
    'Tag for accessibility tests'
  );
  createdIds.tagId = tag.ID;

  // 3. Note Type
  const noteType = await client.createNoteType(
    `A11y Test Note Type ${uniqueSuffix}`,
    'Note type for accessibility tests'
  );
  createdIds.noteTypeId = noteType.ID;

  // 4. Relation Type (needs from/to categories for proper display)
  const relationType = await client.createRelationType({
    name: `A11y Test Relation ${uniqueSuffix}`,
    description: 'Relation type for accessibility tests',
    fromCategoryId: category.ID,
    toCategoryId: category.ID,
  });
  createdIds.relationTypeId = relationType.ID;

  // 5. Groups (need 2 for relation testing, without tags to avoid GORM association issues)
  const group1 = await client.createGroup({
    name: `A11y Test Group 1 ${uniqueSuffix}`,
    description: 'First group for accessibility tests',
    categoryId: category.ID,
  });
  createdIds.groupId = group1.ID;

  const group2 = await client.createGroup({
    name: `A11y Test Group 2 ${uniqueSuffix}`,
    description: 'Second group for accessibility tests',
    categoryId: category.ID,
  });
  createdIds.group2Id = group2.ID;

  // 6. Note (no tags/groups many-to-many associations, to avoid GORM issues — but it
  // does carry an ownerId).
  //
  // ownerId is load-bearing, not incidental. The note-detail heading-order test below
  // renders the owner group's card in the sidebar's "Owner:" disclosure, and that card
  // is where the H1 -> H3 level skip came from (UI bug hunt 2026-07-29, finding 127).
  // Without an owner the note has no owner card, the outline is clean by construction,
  // and '04-a11y-heading-level-skip.spec.ts' passed against the bug for the entire time
  // it existed. ownerId is a scalar foreign key, not one of the associations the
  // original comment was avoiding.
  const note = await client.createNote({
    name: `A11y Test Note ${uniqueSuffix}`,
    description: 'This is a note created for accessibility testing. It contains enough text to test expandable text components and other UI elements.',
    noteTypeId: noteType.ID,
    ownerId: group1.ID,
  });
  createdIds.noteId = note.ID;

  // 7. Query
  const query = await client.createQuery({
    name: `A11y Test Query ${uniqueSuffix}`,
    text: 'SELECT * FROM notes LIMIT 10',
    description: 'Query for accessibility tests',
  });
  createdIds.queryId = query.ID;

  // 8. Relation
  const relation = await client.createRelation({
    name: `A11y Test Relation Instance ${uniqueSuffix}`,
    description: 'Relation instance for accessibility tests',
    fromGroupId: group1.ID,
    toGroupId: group2.ID,
    relationTypeId: relationType.ID,
  });
  createdIds.relationId = relation.ID;

  // 9. A group whose Relations panel has an outgoing row, an incoming row and a
  // mirrored pair (two DB rows shown as one, with the reverse named on its line).
  const pairType = await client.createRelationType({
    name: `A11y Pair ${uniqueSuffix}`,
    fromCategoryId: category.ID,
    toCategoryId: category.ID,
    reverseName: `A11y Pair Back ${uniqueSuffix}`,
  });
  createdIds.pairTypeId = pairType.ID;
  const hub = await client.createGroup({
    name: `A11y Relation Hub ${uniqueSuffix}`,
    categoryId: category.ID,
  });
  createdIds.relationHubId = hub.ID;
  const hubRelations = [
    await client.createRelation({ fromGroupId: hub.ID, toGroupId: group2.ID, relationTypeId: relationType.ID, name: 'Hub outgoing' }),
    await client.createRelation({ fromGroupId: group1.ID, toGroupId: hub.ID, relationTypeId: relationType.ID, description: 'Hub incoming' }),
    await client.createRelation({ fromGroupId: hub.ID, toGroupId: group1.ID, relationTypeId: pairType.ID }),
  ];

  // 10. Single-letter names: a one-character group link and a one-character
  // relation Name link are the smallest targets the relation rows can hold
  // (WCAG 2.5.8 target size, minimum 24x24px).
  const shortType = await client.createRelationType({ name: 'r', fromCategoryId: category.ID, toCategoryId: category.ID });
  createdIds.shortTypeId = shortType.ID;
  const shortA = await client.createGroup({ name: 'A', categoryId: category.ID });
  const shortB = await client.createGroup({ name: 'B', categoryId: category.ID });
  createdIds.shortAId = shortA.ID;
  createdIds.shortBId = shortB.ID;
  const shortRelation = await client.createRelation({ name: 'n', fromGroupId: shortA.ID, toGroupId: shortB.ID, relationTypeId: shortType.ID });

  // The user id for /admin/users/edit (product decision 107). Read, not created:
  // the root-admin invariant guarantees at least one enabled admin exists on every
  // boot, and creating a throwaway account here would need a delete in cleanup that
  // could fail against the "last enabled admin" guard. Nothing is added, so nothing
  // has to be removed.
  const usersResponse = await requestContext.get('/v1/users');
  if (!usersResponse.ok()) {
    throw new Error(`a11y setup: GET /v1/users answered ${usersResponse.status()}`);
  }
  const users = await usersResponse.json();
  if (!Array.isArray(users) || users.length === 0) {
    throw new Error('a11y setup: no user accounts exist, so /admin/users/edit has nothing to render');
  }

  return {
    userId: users[0].ID,
    categoryId: category.ID,
    resourceCategoryId: resourceCategory.ID,
    tagId: tag.ID,
    noteTypeId: noteType.ID,
    relationTypeId: relationType.ID,
    groupId: group1.ID,
    group2Id: group2.ID,
    noteId: note.ID,
    queryId: query.ID,
    relationId: relation.ID,
    relationHubId: hub.ID,
    relationShortGroupId: shortA.ID,
    relationShortTypeId: shortType.ID,
    cleanup: async () => {
      // Delete in reverse dependency order
      try { await client.deleteRelation(shortRelation.ID); } catch { /* ignore cleanup errors */ }
      for (const id of [createdIds.shortAId, createdIds.shortBId]) {
        try { if (id) await client.deleteGroup(id); } catch { /* ignore cleanup errors */ }
      }
      try { if (createdIds.shortTypeId) await client.deleteRelationType(createdIds.shortTypeId); } catch { /* ignore cleanup errors */ }
      for (const r of hubRelations) {
        try { await client.deleteRelation(r.ID); } catch { /* ignore cleanup errors */ }
      }
      try {
        if (createdIds.relationHubId) await client.deleteGroup(createdIds.relationHubId);
      } catch { /* ignore cleanup errors */ }
      try {
        if (createdIds.pairTypeId) await client.deleteRelationType(createdIds.pairTypeId);
      } catch { /* ignore cleanup errors */ }
      try {
        if (createdIds.relationId) await client.deleteRelation(createdIds.relationId);
      } catch { /* ignore cleanup errors */ }
      try {
        if (createdIds.queryId) await client.deleteQuery(createdIds.queryId);
      } catch { /* ignore cleanup errors */ }
      try {
        if (createdIds.noteId) await client.deleteNote(createdIds.noteId);
      } catch { /* ignore cleanup errors */ }
      try {
        if (createdIds.group2Id) await client.deleteGroup(createdIds.group2Id);
      } catch { /* ignore cleanup errors */ }
      try {
        if (createdIds.groupId) await client.deleteGroup(createdIds.groupId);
      } catch { /* ignore cleanup errors */ }
      try {
        if (createdIds.relationTypeId) await client.deleteRelationType(createdIds.relationTypeId);
      } catch { /* ignore cleanup errors */ }
      try {
        if (createdIds.noteTypeId) await client.deleteNoteType(createdIds.noteTypeId);
      } catch { /* ignore cleanup errors */ }
      try {
        if (createdIds.tagId) await client.deleteTag(createdIds.tagId);
      } catch { /* ignore cleanup errors */ }
      try {
        if (createdIds.categoryId) await client.deleteCategory(createdIds.categoryId);
      } catch { /* ignore cleanup errors */ }
      try {
        if (createdIds.resourceCategoryId) await client.deleteResourceCategory(createdIds.resourceCategoryId);
      } catch { /* ignore cleanup errors */ }
      await requestContext.dispose();
    },
  };
}

/**
 * Perform cleanup of cached test data
 */
async function performCleanup(): Promise<void> {
  if (cachedTestData) {
    await cachedTestData.cleanup();
    cachedTestData = null;
    setupPromise = null;
  }
}

export const test = base.extend<A11yFixtures, A11yWorkerFixtures>({
  // ---- Worker-scoped: one ephemeral server per a11y worker ----
  // auto:true ensures it runs before any beforeAll hooks.
  workerServer: [async ({}, use) => {
    const externalUrl = process.env.BASE_URL;
    if (externalUrl) {
      const url = new URL(externalUrl);
      const shareUrl = process.env.SHARE_BASE_URL;
      await use({
        port: parseInt(url.port) || 8181,
        sharePort: shareUrl ? parseInt(new URL(shareUrl).port) || 8183 : 8183,
        proc: null,
      });
      return;
    }

    const server = await startServer();
    await use(server);
    await stopServer(server.proc);
  }, { scope: 'worker', auto: true }],

  baseURL: async ({ workerServer }, use) => {
    await use(`http://127.0.0.1:${workerServer.port}`);
  },

  /**
   * API client for creating test data
   */
  apiClient: async ({ request, baseURL }, use) => {
    if (!baseURL) {
      throw new Error('baseURL must be configured in playwright.config.ts');
    }
    const client = new ApiClient(request, baseURL);
    await use(client);
  },

  /**
   * Test data that is created once per worker and reused.
   * Cleanup happens via test.afterAll() after all tests in each file complete.
   */
  a11yTestData: async ({ baseURL }, use) => {
    if (!baseURL) {
      throw new Error('baseURL must be configured in playwright.config.ts');
    }

    // Use cached data if available, otherwise create new
    if (!cachedTestData) {
      // Use a promise to prevent race conditions when tests run in parallel within same worker
      if (!setupPromise) {
        setupPromise = createTestData(baseURL);
      }
      cachedTestData = await setupPromise;
    }

    // Provide data without cleanup function to tests
    const { cleanup, ...data } = cachedTestData;
    await use(data);
  },

  /**
   * Convenience method for full-page accessibility checks
   */
  checkA11y: async ({ page }, use) => {
    const checkFn = async (options?: A11yCheckOptions) => {
      await expectNoViolations(page, options);
    };
    await use(checkFn);
  },

  /**
   * Convenience method for component-specific accessibility checks
   */
  checkComponentA11y: async ({ page }, use) => {
    const checkFn = async (selector: string, options?: Omit<A11yCheckOptions, 'include'>) => {
      await expectComponentNoViolations(page, selector, options);
    };
    await use(checkFn);
  },
});

export { expect } from '@playwright/test';

// Use test.afterAll for cleanup - this runs after all tests in each file
test.afterAll(async () => {
  await performCleanup();
});

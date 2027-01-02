import { APIRequestContext, APIResponse } from '@playwright/test';
import { shouldUniquifyUpload, uniquifyBuffer } from './unique-upload';

export interface Entity {
  ID: number;
  Name: string;
  Description?: string;
}

export type Tag = Entity;

/** Slots every carrier has, beyond the ones the interfaces below list one by one. */
const EXTRA_SLOTS = [
  'CustomDetailBody', 'CustomRelatedEntities', 'CustomSidebarFooter', 'CustomCardFooter', 'CustomCalendarEntry', 'CustomListEmpty', 'CustomFormGuide',
  'CustomCellHeader', 'CustomShareHeader', 'CustomShareFooter',
] as const;
type ExtraSlots = Partial<Record<(typeof EXTRA_SLOTS)[number] | `${(typeof EXTRA_SLOTS)[number]}CSS`, string>>;

function appendExtraSlots(formData: URLSearchParams, options?: ExtraSlots) {
  for (const slot of EXTRA_SLOTS) {
    if (options?.[slot]) formData.append(slot, options[slot]!);
    if (options?.[`${slot}CSS`]) formData.append(`${slot}CSS`, options[`${slot}CSS`]!);
  }
}

export interface Category extends Entity, ExtraSlots {
  CustomHeader?: string;
  CustomSidebar?: string;
  CustomSummary?: string;
  CustomAvatar?: string;
  CustomListHeader?: string;
  CustomDetailFooter?: string;
  CustomListFooter?: string;
  CustomHoverCard?: string;
  CustomPanelSummary?: string;
  CustomPanelSummaryCSS?: string;
  CustomOwnEntities?: string;
  CustomStatistics?: string;
  CustomStatisticsCSS?: string;
  CustomMRQLResult?: string;
  CustomCSS?: string;
  MetaSchema?: string;
  SectionConfig?: string;
}

export interface ResourceCategory extends Entity, ExtraSlots {
  CustomHeader?: string;
  CustomSidebar?: string;
  CustomSummary?: string;
  CustomAvatar?: string;
  CustomListHeader?: string;
  CustomDetailFooter?: string;
  CustomListFooter?: string;
  CustomHoverCard?: string;
  CustomPanelSummary?: string;
  CustomPanelSummaryCSS?: string;
  CustomPreview?: string;
  CustomLightbox?: string;
  CustomCell?: string;
  CustomCSS?: string;
  MetaSchema?: string;
  AutoDetectRules?: string;
  SectionConfig?: string;
}

export interface NoteType extends Entity, ExtraSlots {
  CustomHeader?: string;
  CustomSidebar?: string;
  CustomSummary?: string;
  CustomAvatar?: string;
  CustomListHeader?: string;
  CustomDetailFooter?: string;
  CustomListFooter?: string;
  CustomHoverCard?: string;
  CustomPanelSummary?: string;
  CustomPanelSummaryCSS?: string;
  ApplyTemplatesToShares?: boolean;
  CustomCSS?: string;
  MetaSchema?: string;
  SectionConfig?: string;
}

export interface Group extends Entity {
  URL?: string;
  CategoryId?: number;
  OwnerId?: number;
  Meta?: any;
}

export interface Note extends Entity {
  StartDate?: string;
  EndDate?: string;
  OwnerId?: number;
  NoteTypeId?: number;
  ShareToken?: string;
}

export interface Query extends Entity {
  Text: string;
  Template?: string;
}

export interface RelationType extends Entity {
  FromCategoryId?: number;
  ToCategoryId?: number;
}

export interface Relation extends Entity {
  FromGroupId: number;
  ToGroupId: number;
  RelationTypeId: number;
}

export interface Series {
  ID: number;
  Name: string;
  Slug: string;
  Meta: Record<string, unknown>;
  Resources?: Resource[];
}

export interface Resource extends Entity {
  Hash?: string;
  ContentType?: string;
  Meta?: Record<string, unknown>;
  seriesId?: number;
  ownMeta?: Record<string, unknown>;
  resourceCategoryId?: number;
  Tags?: Tag[];
}

export interface SearchResult {
  ID: number;
  Name: string;
  Type: string;
  Description?: string;
  URL?: string;
}

export interface NoteBlock {
  id: number;
  createdAt: string;
  updatedAt: string;
  noteId: number;
  type: string;
  position: string;
  content: Record<string, unknown>;
  state: Record<string, unknown>;
}

export class ApiClient {
  constructor(
    public request: APIRequestContext,
    private baseUrl: string
  ) {}

  private async handleResponse<T>(response: APIResponse): Promise<T> {
    if (!response.ok()) {
      const text = await response.text();
      throw new Error(`API error ${response.status()}: ${text}`);
    }
    return response.json();
  }

  private async handleVoidResponse(response: APIResponse): Promise<void> {
    if (!response.ok()) {
      const text = await response.text();
      throw new Error(`API error ${response.status()}: ${text}`);
    }
  }

  /**
   * Retry a request function on transient SQLite "database is locked" errors.
   * These occur when parallel test workers contend for the same SQLite database.
   */
  private async withRetry<T>(fn: () => Promise<T>, maxRetries = 5): Promise<T> {
    for (let attempt = 0; attempt <= maxRetries; attempt++) {
      const start = Date.now();
      try {
        return await fn();
      } catch (err) {
        const elapsed = Date.now() - start;
        const msg = err instanceof Error ? err.message : String(err);
        if (attempt < maxRetries && msg.includes('database is locked')) {
          // Exponential backoff with jitter to avoid thundering herd
          const baseDelay = 500 * Math.pow(2, attempt);
          const jitter = Math.random() * 300;
          const delay = baseDelay + jitter;
          console.log(`[withRetry] attempt ${attempt + 1}/${maxRetries} failed after ${elapsed}ms (database locked), retrying in ${Math.round(delay)}ms`);
          await new Promise(r => setTimeout(r, delay));
          continue;
        }
        throw err;
      }
    }
    throw new Error('withRetry: unreachable');
  }

  /** POST with automatic retry on transient SQLite errors. */
  private async postRetry<T>(url: string, options?: Parameters<APIRequestContext['post']>[1]): Promise<T> {
    return this.withRetry(async () => {
      const response = await this.request.post(url, options);
      return this.handleResponse<T>(response);
    });
  }

  /** POST (void response) with automatic retry on transient SQLite errors. */
  private async postVoidRetry(url: string, options?: Parameters<APIRequestContext['post']>[1]): Promise<void> {
    return this.withRetry(async () => {
      const response = await this.request.post(url, options);
      return this.handleVoidResponse(response);
    });
  }

  /** DELETE with automatic retry on transient SQLite errors. */
  private async deleteRetry(url: string, options?: Parameters<APIRequestContext['delete']>[1]): Promise<void> {
    return this.withRetry(async () => {
      const response = await this.request.delete(url, options);
      return this.handleVoidResponse(response);
    });
  }

  // Tag operations
  async createTag(name: string, description?: string): Promise<Tag> {
    const formData = new URLSearchParams();
    formData.append('name', name);
    if (description) formData.append('Description', description);

    return this.postRetry<Tag>(`${this.baseUrl}/v1/tag`, {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      data: formData.toString(),
    });
  }

  async deleteTag(id: number): Promise<void> {
    return this.postVoidRetry(`${this.baseUrl}/v1/tag/delete?Id=${id}`);
  }

  async mergeTags(winnerId: number, loserIds: number[]): Promise<void> {
    const formData = new URLSearchParams();
    formData.append('Winner', winnerId.toString());
    for (const id of loserIds) {
      formData.append('Losers', id.toString());
    }
    return this.postVoidRetry(`${this.baseUrl}/v1/tags/merge`, {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      data: formData.toString(),
    });
  }

  async bulkDeleteTags(ids: number[]): Promise<void> {
    const formData = new URLSearchParams();
    for (const id of ids) {
      formData.append('ID', id.toString());
    }
    return this.postVoidRetry(`${this.baseUrl}/v1/tags/delete`, {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      data: formData.toString(),
    });
  }

  async getTags(): Promise<Tag[]> {
    const response = await this.request.get(`${this.baseUrl}/v1/tags`);
    return this.handleResponse<Tag[]>(response);
  }

  // Category operations
  async createCategory(
    name: string,
    description?: string,
    options?: Partial<Category>
  ): Promise<Category> {
    const formData = new URLSearchParams();
    formData.append('name', name);
    if (description) formData.append('Description', description);
    if (options?.CustomHeader) formData.append('CustomHeader', options.CustomHeader);
    if (options?.CustomSidebar) formData.append('CustomSidebar', options.CustomSidebar);
    if (options?.CustomSummary) formData.append('CustomSummary', options.CustomSummary);
    if (options?.CustomAvatar) formData.append('CustomAvatar', options.CustomAvatar);
    if (options?.CustomListHeader) formData.append('CustomListHeader', options.CustomListHeader);
    if (options?.CustomDetailFooter) formData.append('CustomDetailFooter', options.CustomDetailFooter);
    if (options?.CustomListFooter) formData.append('CustomListFooter', options.CustomListFooter);
    if (options?.CustomHoverCard) formData.append('CustomHoverCard', options.CustomHoverCard);
    if (options?.CustomPanelSummary) formData.append('CustomPanelSummary', options.CustomPanelSummary);
    if (options?.CustomPanelSummaryCSS) formData.append('CustomPanelSummaryCSS', options.CustomPanelSummaryCSS);
    if (options?.CustomOwnEntities) formData.append('CustomOwnEntities', options.CustomOwnEntities);
    if (options?.CustomStatistics) formData.append('CustomStatistics', options.CustomStatistics);
    if (options?.CustomStatisticsCSS) formData.append('CustomStatisticsCSS', options.CustomStatisticsCSS);
    if (options?.CustomMRQLResult) formData.append('CustomMRQLResult', options.CustomMRQLResult);
    appendExtraSlots(formData, options);
    if (options?.CustomCSS) formData.append('CustomCSS', options.CustomCSS);
    if (options?.MetaSchema) formData.append('MetaSchema', options.MetaSchema);
    if (options?.SectionConfig) formData.append('SectionConfig', options.SectionConfig);

    return this.postRetry<Category>(`${this.baseUrl}/v1/category`, {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      data: formData.toString(),
    });
  }

  async deleteCategory(id: number): Promise<void> {
    return this.postVoidRetry(`${this.baseUrl}/v1/category/delete?Id=${id}`);
  }

  async getCategories(): Promise<Category[]> {
    const response = await this.request.get(`${this.baseUrl}/v1/categories`);
    return this.handleResponse<Category[]>(response);
  }

  // ResourceCategory operations
  async createResourceCategory(
    name: string,
    description?: string,
    options?: {
      CustomHeader?: string;
      CustomSidebar?: string;
      CustomSummary?: string;
      CustomAvatar?: string;
      CustomListHeader?: string;
      CustomDetailFooter?: string;
      CustomListFooter?: string;
      CustomHoverCard?: string;
      CustomPanelSummary?: string;
      CustomPanelSummaryCSS?: string;
      CustomPreview?: string;
      CustomLightbox?: string;
      CustomCell?: string;
      CustomCSS?: string;
      MetaSchema?: string;
      AutoDetectRules?: string;
      SectionConfig?: string;
    } & ExtraSlots
  ): Promise<ResourceCategory> {
    const formData = new URLSearchParams();
    formData.append('name', name);
    if (description) formData.append('Description', description);
    if (options?.CustomHeader) formData.append('CustomHeader', options.CustomHeader);
    if (options?.CustomSidebar) formData.append('CustomSidebar', options.CustomSidebar);
    if (options?.CustomSummary) formData.append('CustomSummary', options.CustomSummary);
    if (options?.CustomAvatar) formData.append('CustomAvatar', options.CustomAvatar);
    if (options?.CustomListHeader) formData.append('CustomListHeader', options.CustomListHeader);
    if (options?.CustomDetailFooter) formData.append('CustomDetailFooter', options.CustomDetailFooter);
    if (options?.CustomListFooter) formData.append('CustomListFooter', options.CustomListFooter);
    if (options?.CustomHoverCard) formData.append('CustomHoverCard', options.CustomHoverCard);
    if (options?.CustomPanelSummary) formData.append('CustomPanelSummary', options.CustomPanelSummary);
    if (options?.CustomPanelSummaryCSS) formData.append('CustomPanelSummaryCSS', options.CustomPanelSummaryCSS);
    if (options?.CustomPreview) formData.append('CustomPreview', options.CustomPreview);
    if (options?.CustomLightbox) formData.append('CustomLightbox', options.CustomLightbox);
    if (options?.CustomCell) formData.append('CustomCell', options.CustomCell);
    appendExtraSlots(formData, options);
    if (options?.CustomCSS) formData.append('CustomCSS', options.CustomCSS);
    if (options?.MetaSchema) formData.append('MetaSchema', options.MetaSchema);
    if (options?.AutoDetectRules) formData.append('AutoDetectRules', options.AutoDetectRules);
    if (options?.SectionConfig) formData.append('SectionConfig', options.SectionConfig);

    return this.postRetry<ResourceCategory>(`${this.baseUrl}/v1/resourceCategory`, {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      data: formData.toString(),
    });
  }

  async deleteResourceCategory(id: number): Promise<void> {
    return this.postVoidRetry(`${this.baseUrl}/v1/resourceCategory/delete?Id=${id}`);
  }

  async getResourceCategories(): Promise<ResourceCategory[]> {
    const response = await this.request.get(`${this.baseUrl}/v1/resourceCategories`);
    return this.handleResponse<ResourceCategory[]>(response);
  }

  // NoteType operations
  async createNoteType(
    name: string,
    description?: string,
    options?: Partial<NoteType>
  ): Promise<NoteType> {
    const formData = new URLSearchParams();
    formData.append('name', name);
    if (description) formData.append('Description', description);
    if (options?.CustomHeader) formData.append('CustomHeader', options.CustomHeader);
    if (options?.CustomSidebar) formData.append('CustomSidebar', options.CustomSidebar);
    if (options?.CustomSummary) formData.append('CustomSummary', options.CustomSummary);
    if (options?.CustomAvatar) formData.append('CustomAvatar', options.CustomAvatar);
    if (options?.CustomListHeader) formData.append('CustomListHeader', options.CustomListHeader);
    if (options?.CustomDetailFooter) formData.append('CustomDetailFooter', options.CustomDetailFooter);
    if (options?.CustomListFooter) formData.append('CustomListFooter', options.CustomListFooter);
    if (options?.CustomHoverCard) formData.append('CustomHoverCard', options.CustomHoverCard);
    if (options?.CustomPanelSummary) formData.append('CustomPanelSummary', options.CustomPanelSummary);
    if (options?.CustomPanelSummaryCSS) formData.append('CustomPanelSummaryCSS', options.CustomPanelSummaryCSS);
    appendExtraSlots(formData, options);
    if (options?.CustomCSS) formData.append('CustomCSS', options.CustomCSS);
    if (options?.MetaSchema) formData.append('MetaSchema', options.MetaSchema);
    if (options?.ApplyTemplatesToShares) formData.append('ApplyTemplatesToShares', 'true');
    if (options?.SectionConfig) formData.append('SectionConfig', options.SectionConfig);

    return this.postRetry<NoteType>(`${this.baseUrl}/v1/note/noteType`, {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      data: formData.toString(),
    });
  }

  async deleteNoteType(id: number): Promise<void> {
    return this.postVoidRetry(`${this.baseUrl}/v1/note/noteType/delete?Id=${id}`);
  }

  // TemplatePartial operations
  async createTemplatePartial(
    name: string,
    content: string,
    description?: string
  ): Promise<{ id: number; name: string; content: string }> {
    const formData = new URLSearchParams();
    formData.append('Name', name);
    formData.append('Content', content);
    if (description) formData.append('Description', description);

    return this.postRetry(`${this.baseUrl}/v1/templatePartial`, {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      data: formData.toString(),
    });
  }

  async deleteTemplatePartial(id: number): Promise<void> {
    return this.postVoidRetry(`${this.baseUrl}/v1/templatePartial/delete?id=${id}`);
  }

  async getNoteTypes(): Promise<NoteType[]> {
    const response = await this.request.get(`${this.baseUrl}/v1/note/noteTypes`);
    return this.handleResponse<NoteType[]>(response);
  }

  // Group operations
  async createGroup(data: {
    name: string;
    description?: string;
    categoryId: number;
    ownerId?: number;
    tags?: number[];
    groups?: number[];
    url?: string;
    meta?: string;
  }): Promise<Group> {
    const formData = new URLSearchParams();
    formData.append('name', data.name);
    if (data.description) formData.append('Description', data.description);
    formData.append('categoryId', data.categoryId.toString());
    if (data.ownerId) formData.append('ownerId', data.ownerId.toString());
    if (data.url) formData.append('URL', data.url);
    if (data.meta) formData.append('Meta', data.meta);
    if (data.tags) {
      data.tags.forEach(tagId => formData.append('tags', tagId.toString()));
    }
    if (data.groups) {
      data.groups.forEach(groupId => formData.append('groups', groupId.toString()));
    }

    return this.postRetry<Group>(`${this.baseUrl}/v1/group`, {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      data: formData.toString(),
    });
  }

  async deleteGroup(id: number): Promise<void> {
    return this.postVoidRetry(`${this.baseUrl}/v1/group/delete?Id=${id}`);
  }

  async getGroups(): Promise<Group[]> {
    const response = await this.request.get(`${this.baseUrl}/v1/groups`);
    return this.handleResponse<Group[]>(response);
  }

  async getGroup(id: number): Promise<Group> {
    const response = await this.request.get(`${this.baseUrl}/v1/group?id=${id}`);
    return this.handleResponse<Group>(response);
  }

  // Note operations
  async createNote(data: {
    name: string;
    description?: string;
    ownerId?: number;
    noteTypeId?: number;
    tags?: number[];
    groups?: number[];
    resources?: number[];
    startDate?: string;
    endDate?: string;
    meta?: string;
  }): Promise<Note> {
    const formData = new URLSearchParams();
    formData.append('Name', data.name);
    if (data.description) formData.append('Description', data.description);
    if (data.ownerId) formData.append('ownerId', data.ownerId.toString());
    if (data.noteTypeId) formData.append('NoteTypeId', data.noteTypeId.toString());
    if (data.startDate) formData.append('startDate', data.startDate);
    if (data.endDate) formData.append('endDate', data.endDate);
    if (data.meta) formData.append('Meta', data.meta);
    if (data.tags) {
      data.tags.forEach(tagId => formData.append('tags', tagId.toString()));
    }
    if (data.groups) {
      data.groups.forEach(groupId => formData.append('groups', groupId.toString()));
    }
    if (data.resources) {
      data.resources.forEach(resourceId => formData.append('Resources', resourceId.toString()));
    }

    return this.postRetry<Note>(`${this.baseUrl}/v1/note`, {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      data: formData.toString(),
    });
  }

  async deleteNote(id: number): Promise<void> {
    return this.postVoidRetry(`${this.baseUrl}/v1/note/delete?Id=${id}`);
  }

  async getNotes(): Promise<Note[]> {
    const response = await this.request.get(`${this.baseUrl}/v1/notes`);
    return this.handleResponse<Note[]>(response);
  }

  async getNote(id: number): Promise<Note> {
    const response = await this.request.get(`${this.baseUrl}/v1/note?id=${id}`);
    return this.handleResponse<Note>(response);
  }

  async addTagsToNotes(noteIds: number[], tagIds: number[]): Promise<void> {
    const formData = new URLSearchParams();
    noteIds.forEach(id => formData.append('ID', id.toString()));
    tagIds.forEach(id => formData.append('EditedId', id.toString()));

    return this.postVoidRetry(`${this.baseUrl}/v1/notes/addTags`, {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      data: formData.toString(),
    });
  }

  async removeTagsFromNotes(noteIds: number[], tagIds: number[]): Promise<void> {
    const formData = new URLSearchParams();
    noteIds.forEach(id => formData.append('ID', id.toString()));
    tagIds.forEach(id => formData.append('EditedId', id.toString()));

    return this.postVoidRetry(`${this.baseUrl}/v1/notes/removeTags`, {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      data: formData.toString(),
    });
  }

  async addGroupsToNotes(noteIds: number[], groupIds: number[]): Promise<void> {
    const formData = new URLSearchParams();
    noteIds.forEach(id => formData.append('ID', id.toString()));
    groupIds.forEach(id => formData.append('EditedId', id.toString()));

    return this.postVoidRetry(`${this.baseUrl}/v1/notes/addGroups`, {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      data: formData.toString(),
    });
  }

  async bulkDeleteNotes(noteIds: number[]): Promise<void> {
    const formData = new URLSearchParams();
    noteIds.forEach(id => formData.append('ID', id.toString()));

    return this.postVoidRetry(`${this.baseUrl}/v1/notes/delete`, {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      data: formData.toString(),
    });
  }

  async updateNote(id: number, data: {
    name?: string;
    description?: string;
    ownerId?: number;
    noteTypeId?: number;
    tags?: number[];
    groups?: number[];
    startDate?: string;
    endDate?: string;
  }): Promise<Note> {
    const formData = new URLSearchParams();
    formData.append('ID', id.toString());
    if (data.name) formData.append('Name', data.name);
    if (data.description !== undefined) formData.append('Description', data.description);
    if (data.ownerId) formData.append('ownerId', data.ownerId.toString());
    if (data.noteTypeId) formData.append('NoteTypeId', data.noteTypeId.toString());
    if (data.startDate) formData.append('startDate', data.startDate);
    if (data.endDate) formData.append('endDate', data.endDate);
    if (data.tags) {
      data.tags.forEach(tagId => formData.append('tags', tagId.toString()));
    }
    if (data.groups) {
      data.groups.forEach(groupId => formData.append('groups', groupId.toString()));
    }

    return this.postRetry<Note>(`${this.baseUrl}/v1/note`, {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      data: formData.toString(),
    });
  }

  // Query operations
  async createQuery(data: {
    name: string;
    text: string;
    description?: string;
    template?: string;
  }): Promise<Query> {
    const formData = new URLSearchParams();
    formData.append('name', data.name);
    formData.append('Text', data.text);
    if (data.description) formData.append('Description', data.description);
    if (data.template) formData.append('Template', data.template);

    return this.postRetry<Query>(`${this.baseUrl}/v1/query`, {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      data: formData.toString(),
    });
  }

  async deleteQuery(id: number): Promise<void> {
    return this.postVoidRetry(`${this.baseUrl}/v1/query/delete?Id=${id}`);
  }

  async getQueries(): Promise<Query[]> {
    const response = await this.request.get(`${this.baseUrl}/v1/queries`);
    return this.handleResponse<Query[]>(response);
  }

  // RelationType operations
  async createRelationType(data: {
    name: string;
    description?: string;
    fromCategoryId?: number;
    toCategoryId?: number;
    reverseName?: string;
  }): Promise<RelationType> {
    const formData = new URLSearchParams();
    formData.append('name', data.name);
    if (data.description) formData.append('Description', data.description);
    if (data.reverseName) formData.append('ReverseName', data.reverseName);
    // The Go backend uses FromCategory/ToCategory (not FromCategoryId/ToCategoryId)
    if (data.fromCategoryId) formData.append('FromCategory', data.fromCategoryId.toString());
    if (data.toCategoryId) formData.append('ToCategory', data.toCategoryId.toString());

    return this.postRetry<RelationType>(`${this.baseUrl}/v1/relationType`, {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      data: formData.toString(),
    });
  }

  async deleteRelationType(id: number): Promise<void> {
    return this.postVoidRetry(`${this.baseUrl}/v1/relationType/delete?Id=${id}`);
  }

  async getRelationTypes(): Promise<RelationType[]> {
    const response = await this.request.get(`${this.baseUrl}/v1/relationTypes`);
    return this.handleResponse<RelationType[]>(response);
  }

  // Relation operations
  async createRelation(data: {
    name?: string;
    description?: string;
    fromGroupId: number;
    toGroupId: number;
    relationTypeId: number;
  }): Promise<Relation> {
    // Send as JSON (like Go API tests do) to get JSON response
    const jsonBody = {
      Name: data.name || '',
      Description: data.description || '',
      FromGroupId: data.fromGroupId,
      ToGroupId: data.toGroupId,
      GroupRelationTypeId: data.relationTypeId,
    };

    return this.postRetry<Relation>(`${this.baseUrl}/v1/relation`, {
      headers: {
        'Content-Type': 'application/json',
      },
      data: JSON.stringify(jsonBody),
    });
  }

  async deleteRelation(id: number): Promise<void> {
    return this.postVoidRetry(`${this.baseUrl}/v1/relation/delete?Id=${id}`);
  }

  // Search
  async search(query: string, limit = 15): Promise<SearchResult[]> {
    const response = await this.request.get(
      `${this.baseUrl}/v1/search?q=${encodeURIComponent(query)}&limit=${limit}`
    );
    return this.handleResponse<SearchResult[]>(response);
  }

  // Bulk operations
  async addTagsToGroups(groupIds: number[], tagIds: number[]): Promise<void> {
    const formData = new URLSearchParams();
    // BulkEditQuery expects ID[] for group IDs and EditedId[] for tag IDs
    groupIds.forEach(id => formData.append('ID', id.toString()));
    tagIds.forEach(id => formData.append('EditedId', id.toString()));

    return this.postVoidRetry(`${this.baseUrl}/v1/groups/addTags`, {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      data: formData.toString(),
    });
  }

  async removeTagsFromGroups(groupIds: number[], tagIds: number[]): Promise<void> {
    const formData = new URLSearchParams();
    // BulkEditQuery expects ID[] for group IDs and EditedId[] for tag IDs
    groupIds.forEach(id => formData.append('ID', id.toString()));
    tagIds.forEach(id => formData.append('EditedId', id.toString()));

    return this.postVoidRetry(`${this.baseUrl}/v1/groups/removeTags`, {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      data: formData.toString(),
    });
  }

  async bulkDeleteGroups(groupIds: number[]): Promise<void> {
    const formData = new URLSearchParams();
    // BulkQuery expects ID[] for group IDs
    groupIds.forEach(id => formData.append('ID', id.toString()));

    return this.postVoidRetry(`${this.baseUrl}/v1/groups/delete`, {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      data: formData.toString(),
    });
  }

  // Resource operations
  async getResources(): Promise<{ ID: number; Name: string; Hash: string; ContentType: string }[]> {
    const response = await this.request.get(`${this.baseUrl}/v1/resources`);
    return this.handleResponse(response);
  }

  async getResourcesPaginated(page: number, pageSize = 50): Promise<{ ID: number; Name: string; Hash: string; ContentType: string }[]> {
    const response = await this.request.get(`${this.baseUrl}/v1/resources?page=${page}&pageSize=${pageSize}`);
    return this.handleResponse(response);
  }

  async createResource(data: {
    filePath: string;
    name: string;
    description?: string;
    ownerId?: number;
    tags?: number[];
    resourceCategoryId?: number;
    seriesSlug?: string;
    seriesId?: number;
    meta?: string;
    contentType?: string;
    /**
     * By default, known trailing-byte-tolerant image fixtures get a unique ASCII marker
     * appended so the server's global content-hash dedup can't resolve this upload to
     * another spec's identical file (see helpers/unique-upload.ts). Strict formats like SVG
     * and video stay exact unless a test deliberately mutates them itself.
     */
    exactBytes?: boolean;
  }): Promise<{ ID: number; Name: string; ContentType: string }> {
    const fs = await import('fs');
    const pathModule = await import('path');

    const rawBuffer = fs.readFileSync(data.filePath);
    const fileBuffer = shouldUniquifyUpload(data.filePath, data.exactBytes)
      ? uniquifyBuffer(rawBuffer)
      : rawBuffer;
    const fileName = pathModule.basename(data.filePath);

    // Build multipart object - the field name must be "resource" to match server
    type MultipartValue = string | number | boolean | {
      name: string;
      mimeType: string;
      buffer: Buffer;
    };
    const multipartData: Record<string, MultipartValue> = {
      resource: {
        name: fileName,
        mimeType: data.contentType || 'image/png',
        buffer: fileBuffer,
      },
      Name: data.name,
    };

    if (data.description) {
      multipartData.Description = data.description;
    }
    if (data.ownerId) {
      multipartData.OwnerId = data.ownerId.toString();
    }
    if (data.resourceCategoryId) {
      multipartData.ResourceCategoryId = data.resourceCategoryId.toString();
    }
    if (data.seriesSlug) {
      multipartData.SeriesSlug = data.seriesSlug;
    }
    if (data.seriesId) {
      multipartData.SeriesId = data.seriesId.toString();
    }
    if (data.meta) {
      multipartData.Meta = data.meta;
    }

    return this.withRetry(async () => {
      const response = await this.request.post(`${this.baseUrl}/v1/resource`, {
        multipart: multipartData,
      });
      // The API returns an array of resources, extract the first one
      const resources = await this.handleResponse<{ ID: number; Name: string; ContentType: string }[]>(response);
      if (!resources || resources.length === 0) {
        throw new Error('No resource returned from API');
      }
      return resources[0];
    });
  }

  async deleteResource(id: number): Promise<void> {
    return this.postVoidRetry(`${this.baseUrl}/v1/resource/delete?Id=${id}`);
  }

  async addTagsToResources(resourceIds: number[], tagIds: number[]): Promise<void> {
    const formData = new URLSearchParams();
    resourceIds.forEach(id => formData.append('ID', id.toString()));
    tagIds.forEach(id => formData.append('EditedId', id.toString()));

    const response = await this.request.post(`${this.baseUrl}/v1/resources/addTags`, {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      data: formData.toString(),
    });
    await this.handleVoidResponse(response);
  }

  async removeTagsFromResources(resourceIds: number[], tagIds: number[]): Promise<void> {
    const formData = new URLSearchParams();
    resourceIds.forEach(id => formData.append('ID', id.toString()));
    tagIds.forEach(id => formData.append('EditedId', id.toString()));

    const response = await this.request.post(`${this.baseUrl}/v1/resources/removeTags`, {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      data: formData.toString(),
    });
    await this.handleVoidResponse(response);
  }

  // Block operations
  async createBlock(
    noteId: number,
    type: string,
    position: string,
    content: Record<string, unknown>
  ): Promise<NoteBlock> {
    return this.postRetry<NoteBlock>(`${this.baseUrl}/v1/note/block`, {
      headers: { 'Content-Type': 'application/json' },
      data: JSON.stringify({
        noteId,
        type,
        position,
        content,
      }),
    });
  }

  async getBlocks(noteId: number): Promise<NoteBlock[]> {
    const response = await this.request.get(`${this.baseUrl}/v1/note/blocks?noteId=${noteId}`);
    return this.handleResponse<NoteBlock[]>(response);
  }

  async getBlock(blockId: number): Promise<NoteBlock> {
    const response = await this.request.get(`${this.baseUrl}/v1/note/block?id=${blockId}`);
    return this.handleResponse<NoteBlock>(response);
  }

  async updateBlockContent(
    blockId: number,
    content: Record<string, unknown>
  ): Promise<NoteBlock> {
    const { noteId } = await this.getBlock(blockId);
    return this.withRetry(async () => {
      const response = await this.request.put(`${this.baseUrl}/v1/note/block?id=${blockId}&noteId=${noteId}`, {
        headers: { 'Content-Type': 'application/json' },
        data: JSON.stringify({ content }),
      });
      return this.handleResponse<NoteBlock>(response);
    });
  }

  async updateBlockState(
    blockId: number,
    state: Record<string, unknown>
  ): Promise<NoteBlock> {
    const { noteId } = await this.getBlock(blockId);
    return this.withRetry(async () => {
      const response = await this.request.patch(`${this.baseUrl}/v1/note/block/state?id=${blockId}&noteId=${noteId}`, {
        headers: { 'Content-Type': 'application/json' },
        data: JSON.stringify({ state }),
      });
      return this.handleResponse<NoteBlock>(response);
    });
  }

  async deleteBlock(blockId: number): Promise<void> {
    const { noteId } = await this.getBlock(blockId);
    return this.deleteRetry(`${this.baseUrl}/v1/note/block?id=${blockId}&noteId=${noteId}`);
  }

  async reorderBlocks(noteId: number, positions: Record<number, string>): Promise<void> {
    return this.postVoidRetry(`${this.baseUrl}/v1/note/blocks/reorder`, {
      headers: { 'Content-Type': 'application/json' },
      data: JSON.stringify({ noteId, positions }),
    });
  }

  // Note sharing operations
  async shareNote(noteId: number): Promise<{ token: string }> {
    const data = await this.postRetry<{ shareToken: string; shareUrl: string }>(
      `${this.baseUrl}/v1/note/share?noteId=${noteId}`
    );
    return { token: data.shareToken };
  }

  async unshareNote(noteId: number): Promise<void> {
    return this.deleteRetry(`${this.baseUrl}/v1/note/share?noteId=${noteId}`);
  }

  async getSharedNotes(): Promise<Note[]> {
    const response = await this.request.get(`${this.baseUrl}/v1/notes?Shared=1`);
    return this.handleResponse<Note[]>(response);
  }

  // Series operations
  async getSeries(id: number): Promise<Series> {
    const response = await this.request.get(`${this.baseUrl}/v1/series?id=${id}`);
    return this.handleResponse<Series>(response);
  }

  async updateSeries(id: number, data: { name?: string; meta?: string }): Promise<Series> {
    const formData = new URLSearchParams();
    formData.append('ID', id.toString());
    if (data.name) formData.append('Name', data.name);
    if (data.meta) formData.append('Meta', data.meta);

    return this.postRetry<Series>(`${this.baseUrl}/v1/series`, {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      data: formData.toString(),
    });
  }

  async deleteSeries(id: number): Promise<void> {
    return this.postVoidRetry(`${this.baseUrl}/v1/series/delete?Id=${id}`);
  }

  async removeResourceFromSeries(resourceId: number): Promise<void> {
    return this.postVoidRetry(`${this.baseUrl}/v1/resource/removeSeries?Id=${resourceId}`);
  }

  // Plugin management
  async getPlugins(): Promise<any[]> {
    const response = await this.withRetry(() =>
      this.request.get(`${this.baseUrl}/v1/plugins/manage`)
    );
    return response.json();
  }

  /** `optional` is the one optional capability to grant; without it none is decided about. */
  async enablePlugin(name: string, optional?: string): Promise<void> {
    await this.withRetry(async () => {
      const response = await this.request.post(`${this.baseUrl}/v1/plugin/enable`, {
        form: { name, ...(optional === undefined ? {} : { optional }) },
      });
      if (response.status() === 400) {
        const text = await response.text();
        if (text.includes('already enabled')) return;
      }
      await this.handleVoidResponse(response);
    });
  }

  async disablePlugin(name: string): Promise<void> {
    await this.withRetry(async () => {
      const response = await this.request.post(`${this.baseUrl}/v1/plugin/disable`, {
        form: { name },
      });
      await this.handleVoidResponse(response);
    });
  }

  /**
   * A plugin's stored schedules. `runs`, `lastStatus` and `nextDueAt` are what a
   * run-now spec asserts on: the first two say a run happened, and the third
   * says the manual run did not re-phase the cadence.
   */
  async getPluginSchedules(name: string): Promise<any[]> {
    const response = await this.withRetry(() =>
      this.request.get(`${this.baseUrl}/v1/plugin/schedules?name=${encodeURIComponent(name)}`)
    );
    return response.json();
  }

  async runPluginScheduleNow(name: string, scheduleId: string): Promise<any> {
    const response = await this.request.post(`${this.baseUrl}/v1/plugin/schedule/run`, {
      form: { name, scheduleId },
      headers: { Accept: 'application/json' },
    });
    return response;
  }

  async savePluginSettings(name: string, values: Record<string, any>): Promise<any> {
    const response = await this.withRetry(() =>
      this.request.post(`${this.baseUrl}/v1/plugin/settings?name=${encodeURIComponent(name)}`, {
        data: values,
      })
    );
    return response.json();
  }

  // Get resource details including hash and series
  async getResource(id: number): Promise<Resource> {
    const response = await this.request.get(`${this.baseUrl}/v1/resource?Id=${id}`);
    return this.handleResponse<Resource>(response);
  }

  // Update a category (e.g. to change Custom* fields or MetaSchema)
  async updateCategory(
    id: number,
    options: Partial<Category> & { name?: string }
  ): Promise<Category> {
    const formData = new URLSearchParams();
    formData.append('ID', id.toString());
    if (options.name) formData.append('name', options.name);
    if (options.Name) formData.append('name', options.Name);
    if (options.Description !== undefined) formData.append('Description', options.Description);
    if (options.CustomHeader !== undefined) formData.append('CustomHeader', options.CustomHeader);
    if (options.CustomSidebar !== undefined) formData.append('CustomSidebar', options.CustomSidebar);
    if (options.CustomSummary !== undefined) formData.append('CustomSummary', options.CustomSummary);
    if (options.CustomAvatar !== undefined) formData.append('CustomAvatar', options.CustomAvatar);
    if (options.MetaSchema !== undefined) formData.append('MetaSchema', options.MetaSchema);
    if (options.SectionConfig !== undefined) formData.append('SectionConfig', options.SectionConfig);
    if (options.CustomCSS !== undefined) formData.append('CustomCSS', options.CustomCSS);
    if (options.CustomPanelSummary !== undefined) formData.append('CustomPanelSummary', options.CustomPanelSummary);

    return this.postRetry<Category>(`${this.baseUrl}/v1/category`, {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      data: formData.toString(),
    });
  }

  // Edit a single meta field at a dot-notation path
  async editMeta(
    entityType: 'group' | 'resource' | 'note',
    entityId: number,
    path: string,
    value: any
  ): Promise<{ ok: boolean; id: number; meta: Record<string, any> }> {
    const formData = new URLSearchParams();
    formData.append('path', path);
    formData.append('value', typeof value === 'string' ? value : JSON.stringify(value));

    return this.postRetry<{ ok: boolean; id: number; meta: Record<string, any> }>(
      `${this.baseUrl}/v1/${entityType}/editMeta?id=${entityId}`,
      {
        headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
        data: formData.toString(),
      }
    );
  }

  // Add resources to a note by updating the note
  async addResourcesToNote(noteId: number, resourceIds: number[]): Promise<Note> {
    // First get the note to preserve its name (uses existing getNote method)
    const existingNote = await this.getNote(noteId);

    const formData = new URLSearchParams();
    formData.append('ID', noteId.toString());
    formData.append('Name', existingNote.Name);
    resourceIds.forEach(id => formData.append('Resources', id.toString()));

    const response = await this.request.post(`${this.baseUrl}/v1/note`, {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      data: formData.toString(),
    });
    return this.handleResponse<Note>(response);
  }
}

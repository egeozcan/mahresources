import type { APIRequestContext, Locator, Page } from '@playwright/test';
import { expect } from '@playwright/test';
import type { ApiClient } from './api-client';

/**
 * The seed the relations UX specs share: Alice's page from the plan.
 *
 *   Alice (Person) works at Acme (Company), paired with "employs"
 *   Alice contributes to Orion (Project), paired with "has contributor"
 *   Alice knows Bob (Person), one-way
 *   Cara (Person) knows Alice, one-way
 *
 * Alice's page: Outgoing 3, Incoming 1 (two incoming rows are folded into their
 * outgoing pairs), count 4.
 */
export interface AliceSeed {
  /** A short unique tag in the category names (long tags make rows wrap and distort the layout checks). */
  stamp: string;
  person: number;
  company: number;
  project: number;
  alice: number;
  bob: number;
  cara: number;
  acme: number;
  orion: number;
  names: { alice: string; bob: string; cara: string; acme: string; orion: string };
  types: { worksAt: string; employs: string; contributesTo: string; hasContributor: string; knows: string };
  rel: { worksAt: number; contributes: number; knowsBob: number; caraKnows: number };
}

export async function seedAlice(apiClient: ApiClient): Promise<AliceSeed> {
  const stamp = Math.random().toString(36).slice(2, 6);
  const person = (await apiClient.createCategory(`RUX Person ${stamp}`)).ID;
  const company = (await apiClient.createCategory(`RUX Company ${stamp}`)).ID;
  const project = (await apiClient.createCategory(`RUX Project ${stamp}`)).ID;
  const names = {
    alice: 'Alice Moreau',
    bob: 'Bob Tanaka',
    cara: 'Cara Lindqvist',
    acme: 'Acme Robotics',
    orion: 'Project Orion',
  };
  const types = {
    worksAt: 'works at',
    employs: 'employs',
    contributesTo: 'contributes to',
    hasContributor: 'has contributor',
    knows: 'knows',
  };
  const alice = (await apiClient.createGroup({ name: names.alice, categoryId: person })).ID;
  const bob = (await apiClient.createGroup({ name: names.bob, categoryId: person })).ID;
  const cara = (await apiClient.createGroup({ name: names.cara, categoryId: person })).ID;
  const acme = (await apiClient.createGroup({ name: names.acme, categoryId: company })).ID;
  const orion = (await apiClient.createGroup({ name: names.orion, categoryId: project })).ID;

  const worksAt = await apiClient.createRelationType({ name: types.worksAt, fromCategoryId: person, toCategoryId: company, reverseName: types.employs });
  const contributesTo = await apiClient.createRelationType({ name: types.contributesTo, fromCategoryId: person, toCategoryId: project, reverseName: types.hasContributor });
  const knows = await apiClient.createRelationType({ name: types.knows, fromCategoryId: person, toCategoryId: person });

  const r1 = await apiClient.createRelation({ fromGroupId: alice, toGroupId: acme, relationTypeId: worksAt.ID, description: 'Since 2021, robotics division' });
  const r2 = await apiClient.createRelation({ fromGroupId: alice, toGroupId: orion, relationTypeId: contributesTo.ID });
  const r3 = await apiClient.createRelation({ fromGroupId: alice, toGroupId: bob, relationTypeId: knows.ID });
  const r4 = await apiClient.createRelation({ fromGroupId: cara, toGroupId: alice, relationTypeId: knows.ID, name: 'College friends', description: 'Met at KTH' });
  return {
    stamp, person, company, project, alice, bob, cara, acme, orion, names, types,
    rel: { worksAt: r1.ID, contributes: r2.ID, knowsBob: r3.ID, caraKnows: r4.ID },
  };
}

/** The reverse row of a relation: the row with its endpoints swapped (found through the list API). */
export async function reverseRowId(request: APIRequestContext, fromGroupId: number, toGroupId: number): Promise<number> {
  const res = await request.get(`/relations.json?FromGroupId=${toGroupId}&ToGroupId=${fromGroupId}`);
  const rows = ((await res.json()).relations ?? []) as Array<{ ID: number }>;
  expect(rows.length, 'the reverse row exists').toBeGreaterThan(0);
  return rows[0].ID;
}

export async function editRelationText(request: APIRequestContext, id: number, fields: { name?: string; description?: string }): Promise<void> {
  if (fields.name !== undefined) {
    const r = await request.post(`/v1/relation/editName?id=${id}`, { form: { name: fields.name } });
    expect(r.ok()).toBe(true);
  }
  if (fields.description !== undefined) {
    const r = await request.post(`/v1/relation/editDescription?id=${id}`, { form: { description: fields.description } });
    expect(r.ok()).toBe(true);
  }
}

export async function setSectionConfig(apiClient: ApiClient, categoryId: number, name: string, relations: Record<string, unknown>): Promise<void> {
  await apiClient.updateCategory(categoryId, { name, SectionConfig: JSON.stringify({ relations }) });
}

/** The group page's Relations details, opened. */
export function relationsPanel(page: Page): Locator {
  return page.locator('details#relations');
}

export function relationRow(page: Page, id: number): Locator {
  return page.locator(`li#relation-${id}`);
}

export function escapeRe(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

/** The text a reader sees on a control: an input's value, or an element's text without its sr-only parts. */
export async function visibleText(control: Locator): Promise<string> {
  return control.evaluate((el) => {
    if (el instanceof HTMLInputElement) return el.value.trim();
    const clone = el.cloneNode(true) as HTMLElement;
    clone.querySelectorAll('.sr-only, [aria-hidden="true"]').forEach((n) => n.remove());
    return (clone.textContent ?? '').replace(/\s+/g, ' ').trim();
  });
}

/** Assert every given control's accessible name starts with its visible text (WCAG 2.5.3). */
export async function expectNamesStartWithVisibleText(controls: Locator): Promise<number> {
  const n = await controls.count();
  for (let i = 0; i < n; i++) {
    const c = controls.nth(i);
    const text = await visibleText(c);
    expect(text, `control ${i} has visible text`).not.toBe('');
    await expect(c).toHaveAccessibleName(new RegExp('^' + escapeRe(text)));
  }
  return n;
}

/**
 * Focus a control and assert that no overflow-clipping ancestor cuts it or its
 * 2px focus ring (a line clamp or an overflow: hidden box around a focusable
 * element hides the ring and the text).
 */
export async function expectFocusRingUnclipped(control: Locator): Promise<void> {
  await control.focus();
  const clippedBy = await control.evaluate((el) => {
    const r = el.getBoundingClientRect();
    const bad: string[] = [];
    for (let p = el.parentElement; p && p !== document.body; p = p.parentElement) {
      const cs = getComputedStyle(p);
      if (cs.overflowX === 'visible' && cs.overflowY === 'visible') continue;
      const pr = p.getBoundingClientRect();
      if (r.top - 2 < pr.top - 0.5 || r.bottom + 2 > pr.bottom + 0.5 || r.left - 2 < pr.left - 0.5 || r.right + 2 > pr.right + 0.5) {
        bad.push(`${p.tagName.toLowerCase()}.${p.className}`);
      }
    }
    return bad;
  });
  expect(clippedBy, 'ancestors that clip the focused control or its ring').toEqual([]);
}

/** The control is not covered or clipped: Playwright's actionability checks pass without clicking. */
export async function expectActionable(control: Locator): Promise<void> {
  await control.click({ trial: true, timeout: 5000 });
}

/** Show or hide descriptions through the user setting, as the Settings page does. */
export async function setShowDescriptions(page: Page, show: boolean): Promise<void> {
  await page.evaluate((v) => {
    (window as any).Alpine.store('savedSetting').localSettings.showDescriptions = v;
  }, show);
}

/** Save "Show Descriptions: off" on the server, as the Settings page does; the next page load reads it. */
export async function saveShowDescriptionsOff(page: Page): Promise<void> {
  const res = await page.request.put('/v1/account/settings/uiSettings', { data: { value: { showDescriptions: false } } });
  expect(res.ok()).toBe(true);
}

/** Forget the saved settings so later specs start from the defaults. */
export async function clearSavedSettings(page: Page): Promise<void> {
  await page.request.delete('/v1/account/settings/uiSettings');
}

/**
 * Every visible box fits inside its own container, not just the document. The
 * site clips overflow-x on the page, so a document-width assertion passes even
 * when a long name is laid out far wider than its heading. Returns the offenders
 * ("tag.class: right edge vs container's").
 */
export async function overflowingBoxes(page: Page, rootSelector = 'body'): Promise<string[]> {
  return page.evaluate((sel) => {
    const out: string[] = [];
    const root = document.querySelector(sel)!;
    const vw = window.innerWidth;
    for (const el of Array.from(root.querySelectorAll('*')) as HTMLElement[]) {
      if (el.closest('.sr-only, [hidden], template, svg, script, style, [x-cloak]')) continue;
      const cs = getComputedStyle(el);
      if (cs.display === 'none' || cs.display === 'inline' || cs.position === 'fixed' || cs.position === 'absolute') continue;
      const r = el.getBoundingClientRect();
      if (r.width === 0 || r.height === 0) continue;
      // The page title (and the title bar around it) is the app-wide heading
      // partial, and the group cards on the relation detail page are the group
      // card component: neither is a relation surface, so neither is checked here.
      // Relation-type list cards are one, so only group cards are excluded.
      if (el.closest('#page-title, .card-meta, article.group-card') || el.contains(document.getElementById('page-title'))) continue;
      const tag = `${el.tagName.toLowerCase()}.${String(el.className).replace(/\s+/g, ' ').slice(0, 60)}`;
      // Text spilling out of its own box (the box fits; its content does not).
      if (el.clientWidth > 0 && el.scrollWidth > el.clientWidth + 1 && cs.overflowX === 'visible') {
        out.push(`${tag}: content ${el.scrollWidth}px in a ${el.clientWidth}px box`);
      }
      if (r.right > vw + 1 || r.left < -1) out.push(`${tag}: ${Math.round(r.left)}..${Math.round(r.right)} outside the ${vw}px viewport`);
      const p = el.parentElement;
      if (p && p !== document.body) {
        const pcs = getComputedStyle(p);
        if (pcs.display !== 'inline' && pcs.position !== 'fixed') {
          const pr = p.getBoundingClientRect();
          const padR = parseFloat(pcs.paddingRight) || 0;
          if (pr.width > 0 && r.right > pr.right - padR + 1.5 && pcs.overflowX === 'visible') {
            out.push(`${tag}: right ${Math.round(r.right)} past its parent's content edge ${Math.round(pr.right - padR)}`);
          }
        }
      }
    }
    return out;
  }, rootSelector);
}


/**
 * Hold the JS bundle (main.js) until the returned function is called, so a page
 * is parsed and painted with no Alpine, no confirmAction and no dialog store.
 */
export async function holdMainBundle(page: Page): Promise<() => void> {
  let release: () => void = () => {};
  const held = new Promise<void>((resolve) => { release = resolve; });
  await page.route('**/public/dist/main.js*', async (route) => { await held; await route.continue(); });
  return release;
}

/** Click the middle of a control with the mouse, whatever its state: a disabled control must swallow the click. */
export async function pressAtCentre(page: Page, control: Locator): Promise<void> {
  const box = (await control.boundingBox())!;
  await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2);
}

/**
 * The text node containing `needle` inside `el` is painted: its Range has a
 * real size and lies inside the element's own (clipping) box. A wrapper can be
 * visible, and the text still fully clipped away.
 */
export async function expectTextPainted(el: Locator, needle: string): Promise<void> {
  const m = await el.evaluate((root, n) => {
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    let node: Node | null;
    while ((node = walker.nextNode())) {
      if ((node.textContent ?? '').includes(n)) {
        const range = document.createRange();
        range.selectNodeContents(node);
        const t = range.getBoundingClientRect();
        const c = root.getBoundingClientRect();
        return { found: true, w: t.width, h: t.height, dl: t.left - c.left, dt: t.top - c.top, dr: c.right - t.right, db: c.bottom - t.bottom };
      }
    }
    return { found: false } as const;
  }, needle);
  expect(m.found, `a text node containing "${needle}"`).toBe(true);
  if (!m.found) return;
  expect(m.w, `"${needle}" has width`).toBeGreaterThan(0);
  expect(m.h, `"${needle}" has height`).toBeGreaterThan(0);
  for (const [side, d] of [['left', m.dl], ['top', m.dt], ['right', m.dr], ['bottom', m.db]] as const) {
    expect(d, `"${needle}" fits inside the clamp on the ${side}`).toBeGreaterThanOrEqual(-0.5);
  }
}

/**
 * Row controls on both sides of the 32rem container switch: stacked as equal-width
 * 44px targets under the content below it, beside the content above it.
 * `list` is the ul.relation-list (the container) of either surface.
 */
export async function expectControlsBreakpoint(list: Locator): Promise<void> {
  const first = list.locator('> li').first();
  await expect(first).toBeVisible();
  const measure = async () => first.evaluate((li) => {
    const r = (e: Element) => e.getBoundingClientRect();
    const main = li.querySelector('.relation-row__main')!;
    const controls = li.querySelector('.relation-row__controls')!;
    const buttons = Array.from(li.querySelectorAll('.relation-row__action, input[type="submit"]')).map((b) => ({ w: r(b).width, h: r(b).height }));
    return { mainBottom: r(main).bottom, controlsTop: r(controls).top, buttons };
  });
  for (const rem of [20, 28.5, 31.5]) {
    await list.evaluate((el, w) => { (el as HTMLElement).style.width = `${w}rem`; }, rem);
    const m = await measure();
    expect(m.controlsTop, `${rem}rem: controls under the content`).toBeGreaterThanOrEqual(m.mainBottom - 1);
    expect(m.buttons.length).toBeGreaterThanOrEqual(3);
    for (const b of m.buttons) expect(b.h, `${rem}rem: 44px tall`).toBeGreaterThanOrEqual(44);
    const widths = m.buttons.map((b) => b.w);
    expect(Math.max(...widths) - Math.min(...widths), `${rem}rem: equal widths ${widths}`).toBeLessThanOrEqual(1);
  }
  for (const rem of [32.5, 40]) {
    await list.evaluate((el, w) => { (el as HTMLElement).style.width = `${w}rem`; }, rem);
    const m = await measure();
    expect(m.controlsTop, `${rem}rem: controls beside the content, not wrapped`).toBeLessThan(m.mainBottom - 1);
  }
}

/**
 * Where a return to the group page's Relations panel lands (plan R6). The page
 * does no focus work of its own: the browser's fragment navigation scrolls to
 * the target, applies :target and sets the sequential focus navigation starting
 * point there. So this checks the panel is open, `targetId` is the :target and in
 * view, and that Tab continues from it: the first focus lands on the first
 * focusable element inside the target (or on the next focusable element in
 * document order when the target holds none).
 */
export async function expectReturnLanding(page: Page, targetId: string): Promise<void> {
  const panel = page.locator('details#relations');
  await expect(panel).toHaveAttribute('open', '');
  const target = page.locator(`[id="${targetId}"]`);
  await expect(target).toHaveCount(1);
  await expect.poll(() => target.evaluate((el) => el.matches(':target'))).toBe(true);
  await expect(target).toBeInViewport();
  await page.keyboard.press('Tab');
  const landed = await page.evaluate((id) => {
    const el = document.getElementById(id)!;
    const active = document.activeElement as HTMLElement | null;
    const selector = 'a[href], button:not([disabled]), input:not([disabled]):not([type="hidden"]), select, textarea, summary, [tabindex]:not([tabindex="-1"])';
    const first = el.querySelector(selector);
    return { inside: !!active && el.contains(active), isFirst: !!first && first === active };
  }, targetId);
  expect(landed.inside, 'Tab from the return target lands inside it').toBe(true);
  expect(landed.isFirst, 'Tab lands on its first focusable element').toBe(true);
}

/** A return whose row is gone: the panel is open and its summary is in view. */
export async function expectReturnToSummary(page: Page): Promise<void> {
  await expect(page.locator('details#relations')).toHaveAttribute('open', '');
  await expect(page.locator('details#relations > summary')).toBeInViewport();
}

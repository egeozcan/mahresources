// What a fill of the template editors (a preset, a copy, an import, a loaded
// revision, a whole-template Apply) does to the slot clusters, and how it says
// so. A fill opens the first few clusters it wrote, in page order, so a
// thirteen-slot fill does not rebuild the whole wall of editors, and it names
// every slot it wrote in the control's own status line, so the clusters that
// stayed closed are still accounted for.

// How many clusters one fill opens.
export const FILL_OPEN_LIMIT = 3;

// The cluster slot a form field belongs to: a slot's CSS companion travels with
// its template (CustomHeaderCSS -> CustomHeader). CustomCSS is its own cluster.
export function slotOfField(field) {
  if (field === 'CustomCSS') return field;
  return field.endsWith('CSS') ? field.slice(0, -3) : field;
}

// "A", "A and B", "A, B and C".
export function joinNames(names) {
  if (names.length <= 1) return names.join('');
  return `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`;
}

// The sentence a fill leaves in its status line. A slot the fill emptied is
// named too: an import that clears an authored Header must not pass in silence,
// since Save would then persist the deletion.
export function fillSentence(labels, clearedLabels = []) {
  if (!labels.length && !clearedLabels.length) return '';
  const parts = [];
  if (labels.length) parts.push(`Filled ${joinNames(labels)}.`);
  if (clearedLabels.length) parts.push(`Cleared ${joinNames(clearedLabels)}.`);
  const count = labels.length + clearedLabels.length;
  const keep = clearedLabels.length ? (count === 1 ? 'this change' : 'these changes') : (count === 1 ? 'it' : 'them');
  parts.push(`Press Save to keep ${keep}.`);
  return parts.join(' ');
}

// The clusters of the page, in page order.
// The page, or nothing where there is no document (a unit test of a caller).
const thePage = () => (typeof document === 'undefined' ? null : document);

export function pageClusters(root = thePage()) {
  if (!root) return [];
  return Array.from(root.querySelectorAll('details[data-template-cluster]'));
}

// The clusters the fields were written to, in page order. A field with no
// cluster on this form (another carrier's slot, MetaSchema) is ignored.
export function writtenClusters(fields, root = thePage()) {
  const slots = new Set(fields.map(slotOfField));
  return pageClusters(root).filter((el) => slots.has(el.getAttribute('data-template-cluster') || ''));
}

const labelOf = (el) => el.getAttribute('data-template-label') || el.getAttribute('data-template-cluster') || '';

// The fields, among those about to be written, that hold text now and will be
// empty after the write. Call it before writing.
export function clearedFields(fields, current, next) {
  return fields.filter((field) => String(current(field) || '').trim() !== '' && String(next(field) || '').trim() === '');
}

// reportFill opens the first `limit` clusters the fields were written to or
// emptied in, in page order, and returns the names with the sentence that names
// them all. A cluster whose CSS alone was emptied while its template was written
// counts as filled. A cluster whose template was emptied is cleared, even when
// its CSS was written: "Filled Header" must not cover deleted markup. Its CSS
// write is then named on its own ("Header CSS").
export function reportFill(fields, { root = thePage(), limit = FILL_OPEN_LIMIT, cleared = [] } = {}) {
  const templateCleared = new Set(cleared.filter((field) => slotOfField(field) === field || field === 'CustomCSS').map(slotOfField));
  const clearedClusters = writtenClusters(cleared, root).filter((el) => {
    const slot = el.getAttribute('data-template-cluster') || '';
    return templateCleared.has(slot) || !writtenClusters(fields, root).includes(el);
  });
  const clearedSet = new Set(clearedClusters);
  const filledClusters = writtenClusters(fields, root);
  const touched = new Set([...filledClusters, ...clearedClusters]);
  pageClusters(root).filter((el) => touched.has(el)).slice(0, limit).forEach((el) => { el.open = true; });
  const labels = filledClusters
    .filter((el) => !clearedSet.has(el) || fields.some((f) => slotOfField(f) === el.getAttribute('data-template-cluster') && f !== slotOfField(f)))
    .map((el) => (clearedSet.has(el) ? `${labelOf(el)} CSS` : labelOf(el)));
  const clearedLabels = clearedClusters.map(labelOf);
  return { labels, clearedLabels, sentence: fillSentence(labels, clearedLabels) };
}

// The sections a whole-template request can name, grouped for the picker by the
// group heading each cluster sits under (its data-template-group), in the order
// the groups first appear.
export function groupSections(sections) {
  const groups = [];
  for (const section of sections) {
    const name = section.group || '';
    let group = groups.find((g) => g.name === name);
    if (!group) {
      group = { name, sections: [] };
      groups.push(group);
    }
    group.sections.push(section);
  }
  return groups;
}

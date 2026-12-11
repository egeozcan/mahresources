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

// The sentence a fill leaves in its status line.
export function fillSentence(labels) {
  if (!labels.length) return '';
  return `Filled ${joinNames(labels)}. Press Save to keep ${labels.length === 1 ? 'it' : 'them'}.`;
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

// reportFill opens the first `limit` clusters the fields were written to and
// returns their names, in page order, with the sentence that names them all.
export function reportFill(fields, { root = thePage(), limit = FILL_OPEN_LIMIT } = {}) {
  const clusters = writtenClusters(fields, root);
  clusters.slice(0, limit).forEach((el) => { el.open = true; });
  const labels = clusters.map((el) => el.getAttribute('data-template-label') || el.getAttribute('data-template-cluster') || '');
  return { labels, sentence: fillSentence(labels) };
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

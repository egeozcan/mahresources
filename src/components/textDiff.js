import * as Diff from 'diff';

/** Unchanged lines kept either side of a change before the rest is folded away. */
const CONTEXT_LINES = 3;

/** A run of unchanged lines shorter than this is never worth a fold control. */
const MIN_FOLD_LINES = 6;

/**
 * Combined size above which the diff asks before running. Both bodies are
 * fetched whole and compared line by line, so a large log or dump would freeze
 * the tab with no warning and no way out. The prompt carries the real number, so
 * the person deciding can see what they are agreeing to.
 */
const CONFIRM_ABOVE_BYTES = 2 * 1024 * 1024;

/**
 * Bytes, not code units: the fetched comparator is given a file size, and a
 * description in a script where every character is three bytes would otherwise
 * measure at a third of what the label beside it reports.
 */
function utf8Length(text) {
  if (typeof TextEncoder === 'undefined') return text.length;
  return new TextEncoder().encode(text).length;
}

function formatBytes(bytes) {
  if (!bytes) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit += 1;
  }
  return `${unit === 0 ? value : value.toFixed(1)} ${units[unit]}`;
}

/**
 * Names one side of the patch. The pane titles are typeset with an em dash and a
 * middle dot, and the patch library follows git in escaping a non-ASCII filename
 * to octal, which turns a readable header into `\342\200\224`. Only the
 * decoration this page adds is folded down; a name written in another script is
 * left for the library to quote, which is lossless.
 */
function patchName(value) {
  const name = String(value || '')
    .replace(/[\u2013\u2014\u00b7]/g, '-')
    .replace(/\u2026/g, '...')
    .trim();
  return name || 'file';
}

/**
 * @param {object} options
 * @param {string|null} [options.leftUrl] fetched when the text is not supplied inline
 * @param {string|null} [options.rightUrl]
 * @param {string|null} [options.leftText] supplied inline by the group comparison
 * @param {string|null} [options.rightText]
 * @param {number} [options.totalBytes] combined size, used to decide whether to ask first
 * @param {string} [options.leftName] names the two sides in the copied patch's headers
 * @param {string} [options.rightName]
 */
export function textDiff({
  leftUrl = null,
  rightUrl = null,
  leftText = null,
  rightText = null,
  totalBytes = 0,
  leftName = 'left',
  rightName = 'right',
}) {
  /** The group comparison supplies its text directly; nothing is fetched. */
  const isInline = leftText !== null && rightText !== null;

  return {
    mode: 'unified',
    loading: true,
    error: null,
    // Set when the pair is large enough to ask first. The fetch has not started.
    needsConfirmation: false,
    totalBytes,
    leftText: leftText ?? '',
    rightText: rightText ?? '',
    unifiedDiff: [],
    splitLeft: [],
    splitRight: [],
    // What the template loops over: hidden rows dropped, each collapsed run
    // replaced by a single fold row. Rebuilt when a fold opens.
    unifiedRows: [],
    splitLeftRows: [],
    splitRightRows: [],
    stats: { added: 0, removed: 0 },
    changeCount: 0,
    activeChange: -1,
    // Fold ids the reader has expanded. A fold hides unchanged lines only.
    expandedFolds: [],
    copied: false,
    _abort: null,
    _copiedTimer: null,
    // The component's own root element, captured while `init` is running, which
    // is the only time `$el` names it. Read from a method, `$el` is whichever
    // element's expression made the call — the toolbar button for change
    // navigation, the fold control for an expansion — and searching inside one
    // of those finds none of the diff.
    _root: null,

    get sizeLabel() {
      return formatBytes(this.totalBytes);
    },

    async init() {
      this._root = this.$el;

      // Inline text costs nothing to fetch and everything to diff, so it is
      // measured here rather than declared by the caller. The gate is about the
      // comparison, not the transfer.
      if (isInline && !this.totalBytes) {
        this.totalBytes = utf8Length(leftText) + utf8Length(rightText);
      }

      if (this.totalBytes > CONFIRM_ABOVE_BYTES) {
        this.needsConfirmation = true;
        this.loading = false;
        return;
      }

      await this.load();
    },

    async load() {
      this.needsConfirmation = false;
      this.loading = true;
      this.error = null;

      if (isInline) {
        this.computeDiff();
        this.loading = false;
        return;
      }

      // Leaving the page mid-fetch used to leave two full-size downloads running.
      // A second load supersedes the first rather than joining it, and the local
      // handle is what the error path aborts — reading `this._abort` there would
      // cancel whichever load started last, not the one that failed.
      if (this._abort) this._abort.abort();
      const controller = new AbortController();
      this._abort = controller;
      const signal = controller.signal;

      try {
        const [leftRes, rightRes] = await Promise.all([
          fetch(leftUrl, { signal }),
          fetch(rightUrl, { signal }),
        ]);

        if (!leftRes.ok || !rightRes.ok) {
          const failed = !leftRes.ok ? leftRes : rightRes;
          // The sibling's body is still streaming, and nothing is going to read
          // it: one side missing means there is no diff to build.
          controller.abort();
          throw new Error(`Could not load the file to compare (HTTP ${failed.status}).`);
        }

        this.leftText = await leftRes.text();
        this.rightText = await rightRes.text();
        this.computeDiff();
      } catch (e) {
        if (e.name === 'AbortError') return;
        this.error = e.message;
      } finally {
        this.loading = false;
      }
    },

    destroy() {
      if (this._abort) this._abort.abort();
      clearTimeout(this._copiedTimer);
    },

    computeDiff() {
      const diff = Diff.diffLines(this.leftText, this.rightText);

      this.unifiedDiff = [];
      this.splitLeft = [];
      this.splitRight = [];
      this.expandedFolds = [];

      let leftNum = 0;
      let rightNum = 0;
      let added = 0;
      let removed = 0;
      let changeIndex = 0;

      // A file that does not end in a newline differs from one that does, and
      // splitting on '\n' throws that away: "a" and "a\n" both become ["a"], so
      // the pair rendered as an identical removed and added row with nothing to
      // say why. Marked on the last row of the side it applies to, the way a
      // patch marks it.
      const leftEndsClean = this.leftText === '' || this.leftText.endsWith('\n');
      const rightEndsClean = this.rightText === '' || this.rightText.endsWith('\n');
      // Only when the two sides disagree about it. The marker explains a
      // difference, and the group comparison feeds this plain fields that never
      // end in a newline — an unconditional marker sat under an unchanged line
      // of two identical descriptions.
      const markLeft = !leftEndsClean && rightEndsClean;
      const markRight = !rightEndsClean && leftEndsClean;

      // Pair each removal with the addition opposite it, so the split view puts
      // the two halves of one change on the same row and a single changed token
      // can be marked instead of the whole line being struck out and rewritten.
      const parts = [];
      for (const part of diff) {
        const lines = part.value.split('\n');
        if (lines[lines.length - 1] === '') lines.pop();
        parts.push({ added: part.added, removed: part.removed, lines });
      }

      for (let i = 0; i < parts.length; i++) {
        const part = parts[i];

        if (!part.added && !part.removed) {
          for (const line of part.lines) {
            leftNum++;
            rightNum++;
            this.unifiedDiff.push({
              type: 'context', prefix: ' ', content: line, segments: null,
              leftNum, rightNum, changeIndex: null,
            });
            this.splitLeft.push({ num: leftNum, content: line, segments: null, changed: false, blank: false, changeIndex: null });
            this.splitRight.push({ num: rightNum, content: line, segments: null, changed: false, blank: false, changeIndex: null });
          }
          continue;
        }

        const next = parts[i + 1];
        const removedLines = part.removed ? part.lines : [];
        const addedLines = part.removed && next && next.added ? next.lines : (part.added ? part.lines : []);
        if (part.removed && next && next.added) i++;

        const pairedCount = Math.min(removedLines.length, addedLines.length);
        const pairs = [];
        for (let p = 0; p < pairedCount; p++) {
          pairs.push(wordSegments(removedLines[p], addedLines[p]));
        }

        const unifiedStart = this.unifiedDiff.length;
        for (let p = 0; p < removedLines.length; p++) {
          leftNum++;
          removed++;
          this.unifiedDiff.push({
            type: 'removed', prefix: '-', content: removedLines[p],
            segments: p < pairedCount ? pairs[p][0] : null,
            leftNum, rightNum: null,
            changeIndex: this.unifiedDiff.length === unifiedStart ? changeIndex : null,
          });
        }
        for (let p = 0; p < addedLines.length; p++) {
          rightNum++;
          added++;
          this.unifiedDiff.push({
            type: 'added', prefix: '+', content: addedLines[p],
            segments: p < pairedCount ? pairs[p][1] : null,
            leftNum: null, rightNum,
            changeIndex: this.unifiedDiff.length === unifiedStart ? changeIndex : null,
          });
        }

        const splitStart = this.splitLeft.length;
        let pairedLeft = leftNum - removedLines.length;
        let pairedRight = rightNum - addedLines.length;
        const rowCount = Math.max(removedLines.length, addedLines.length);
        for (let p = 0; p < rowCount; p++) {
          const l = p < removedLines.length ? removedLines[p] : null;
          const r = p < addedLines.length ? addedLines[p] : null;
          const anchor = this.splitLeft.length === splitStart ? changeIndex : null;
          this.splitLeft.push(l === null
            ? { num: null, content: '', segments: null, changed: false, blank: true, changeIndex: anchor }
            : { num: ++pairedLeft, content: l, segments: p < pairedCount ? pairs[p][0] : null, changed: true, blank: false, changeIndex: anchor });
          this.splitRight.push(r === null
            ? { num: null, content: '', segments: null, changed: false, blank: true, changeIndex: anchor }
            : { num: ++pairedRight, content: r, segments: p < pairedCount ? pairs[p][1] : null, changed: true, blank: false, changeIndex: anchor });
        }

        changeIndex++;
      }

      markLastRow(this.splitLeft, (row) => !row.blank, markLeft);
      markLastRow(this.splitRight, (row) => !row.blank, markRight);
      markLastRow(this.unifiedDiff, (row) => row.type !== 'added', markLeft);
      markLastRow(this.unifiedDiff, (row) => row.type !== 'removed', markRight);

      // Each view gets its own fold pass because a change occupies one split row
      // and two unified ones, so a single index-based map would fold the two at
      // different places. Marking the rows themselves keeps that honest.
      const foldRanges = collapsibleRanges(this.splitLeft);
      applyFolds(this.splitLeft, foldRanges);
      applyFolds(this.splitRight, foldRanges);
      applyFolds(this.unifiedDiff, collapsibleRanges(
        this.unifiedDiff.map((row) => ({ changed: row.type !== 'context', blank: false })),
      ));

      this.changeCount = changeIndex;
      this.stats = { added, removed };
      this.activeChange = -1;
      this.rebuildDisplay();
    },

    rebuildDisplay() {
      this.unifiedRows = foldRows(this.unifiedDiff, this.expandedFolds);
      this.splitLeftRows = foldRows(this.splitLeft, this.expandedFolds);
      this.splitRightRows = foldRows(this.splitRight, this.expandedFolds);
    },

    /**
     * What a screen reader hears in a row's gutter. The +/- is decoration and
     * the colour is not read at all, so without this a diff is announced as a
     * list of line numbers and text with no indication of what changed.
     *
     * It goes on the gutter cell rather than in a visually-hidden span because
     * a span is a node per row, and this view exists to keep a four-thousand-line
     * diff to one element per visible line.
     */
    rowLabel(line, side) {
      if (!line || line.fold || line.blank) return '';

      if (side) {
        const where = line.num ? ` line ${line.num}` : '';
        if (!line.changed) return `Unchanged${where}`;
        return `${side === 'right' ? 'Added' : 'Removed'}${where}`;
      }

      // The unified view has two gutters and one of them is hidden, so a row is
      // announced once. Both numbers when they have drifted apart, which is the
      // whole reason there are two.
      if (line.type === 'added') return `Added line ${line.rightNum}`;
      if (line.type === 'removed') return `Removed line ${line.leftNum}`;
      if (line.leftNum === line.rightNum) return `Unchanged line ${line.leftNum}`;
      return `Unchanged, old line ${line.leftNum}, new line ${line.rightNum}`;
    },

    /**
     * Opens one fold. Focus lands on the first line it revealed: activating the
     * control removes it from the page, and without this the reader is returned
     * to the document with several thousand lines between them and their place.
     */
    expandFold(id, event) {
      if (!id || this.expandedFolds.includes(id)) return;
      this.expandedFolds.push(id);
      this.rebuildDisplay();
      // Scoped to the pane the control was in: the split view gives both columns
      // the same fold ids, so a search from the root answers the right pane's
      // control with the left pane's line.
      const pane = event && event.target instanceof Element ? event.target.closest('.compare-diff') : null;
      // Only once mounted: without a root there is nothing to search and no
      // focus to move, which is the state the unit tests drive this in.
      if (this._root) this.$nextTick(() => this.focusRevealed(id, 0, pane));
    },

    /**
     * The revealed rows are not in the DOM by the next tick — `x-for` rebuilds a
     * list this size across more than one frame — so this waits for them rather
     * than looking once and giving up.
     */
    focusRevealed(id, attempt = 0, pane = null) {
      const within = pane && pane.isConnected ? pane : this._root;
      const revealed = within.querySelector(`[data-fold="${id}"]`);
      if (revealed instanceof HTMLElement) {
        revealed.setAttribute('tabindex', '-1');
        revealed.focus({ preventScroll: true });
        // Confirmed, not assumed: a render still in flight can replace the node
        // this just focused, which puts the reader back on the document.
        if (document.activeElement === revealed) {
          revealed.scrollIntoView({ block: 'center', behavior: 'auto' });
          return;
        }
      }
      if (attempt < 30) requestAnimationFrame(() => this.focusRevealed(id, attempt + 1, pane));
    },

    expandAll() {
      this.expandedFolds = [...this.allFoldIds()];
      this.rebuildDisplay();
    },

    allFoldIds() {
      const ids = new Set();
      for (const row of this.splitLeft) if (row.foldId) ids.add(row.foldId);
      for (const row of this.unifiedDiff) if (row.foldId) ids.add(row.foldId);
      return ids;
    },

    get hasFolds() {
      return this.expandedFolds.length < this.allFoldIds().size;
    },

    /** Moves to the next or previous change and scrolls it into view. */
    goToChange(delta) {
      if (this.changeCount === 0) return;
      let next = this.activeChange + delta;
      if (next < 0) next = this.changeCount - 1;
      if (next >= this.changeCount) next = 0;
      this.activeChange = next;
      this.$nextTick(() => {
        const target = this._root.querySelector(`[data-change="${this.activeChange}"]`);
        if (target) target.scrollIntoView({ block: 'center', behavior: 'auto' });
      });
    },

    /**
     * The diff as a patch, so it can leave the page. Selecting thousands of
     * rendered rows is the only alternative. Built by the diff library rather
     * than from the rendered rows, which carry no file or hunk headers and so
     * produce something that reads as a patch but applies as nothing.
     */
    asUnifiedText() {
      return Diff.createTwoFilesPatch(patchName(leftName), patchName(rightName), this.leftText, this.rightText);
    },

    async copyPatch() {
      try {
        await navigator.clipboard.writeText(this.asUnifiedText());
        this.copied = true;
        // Cleared, or a second copy inside the window is reported as finished by
        // the first one's timer.
        clearTimeout(this._copiedTimer);
        this._copiedTimer = setTimeout(() => { this.copied = false; }, 1600);
      } catch (e) {
        this.copied = false;
      }
    },

    /**
     * WAI-ARIA radiogroup keyboard pattern for the segmented mode control.
     * Right/Down select the next option and Left/Up the previous one, wrapping at
     * either end; Home and End select the first and last. Selecting moves focus
     * to the newly checked radio (roving tabindex), and every other key is left
     * alone so Tab still leaves the group.
     */
    onRadiogroupKeydown(e, stateKey, values) {
      // Down and Up as well as Right and Left: the pattern specifies both pairs,
      // and which one a reader reaches for depends on how they read the control.
      const forward = e.key === 'ArrowRight' || e.key === 'ArrowDown';
      const back = e.key === 'ArrowLeft' || e.key === 'ArrowUp';
      if (!forward && !back && e.key !== 'Home' && e.key !== 'End') {
        return;
      }
      e.preventDefault();
      const currentIdx = values.indexOf(this[stateKey]);
      let nextIdx = currentIdx;
      if (forward) nextIdx = (currentIdx + 1) % values.length;
      else if (back) nextIdx = (currentIdx - 1 + values.length) % values.length;
      else if (e.key === 'Home') nextIdx = 0;
      else if (e.key === 'End') nextIdx = values.length - 1;
      this[stateKey] = values[nextIdx];
      const group = e.currentTarget;
      this.$nextTick(() => {
        const checked = group.querySelector('[role="radio"][aria-checked="true"]');
        if (checked instanceof HTMLElement) checked.focus();
      });
    }
  };
}

/**
 * Splits two paired lines into `{ text, changed }` runs so only the part that
 * actually differs is marked. Returns `[null, null]` when the lines share
 * nothing, where marking every token is noisier than marking the whole line.
 */
/**
 * Runs of unchanged rows long enough to be worth folding, as `{start, length}`
 * over the hidden portion only — the context window either side stays visible.
 */
function collapsibleRanges(rows) {
  const ranges = [];
  let runStart = -1;
  for (let i = 0; i <= rows.length; i++) {
    const unchanged = i < rows.length && !rows[i].changed && !rows[i].blank;
    if (unchanged && runStart === -1) runStart = i;
    if (!unchanged && runStart !== -1) {
      const leading = runStart === 0 ? 0 : CONTEXT_LINES;
      const trailing = i === rows.length ? 0 : CONTEXT_LINES;
      const hidden = i - runStart - leading - trailing;
      if (hidden >= MIN_FOLD_LINES) {
        ranges.push({ start: runStart + leading, length: hidden });
      }
      runStart = -1;
    }
  }
  return ranges;
}

/**
 * Drops rows inside a still-collapsed run and puts one fold row in their place.
 * Doing it here rather than with per-row conditions in the template is what keeps
 * a four-thousand-line diff to one element per visible line.
 */
function foldRows(rows, expanded) {
  const out = [];
  for (const row of rows) {
    if (!row.foldId || expanded.includes(row.foldId)) {
      out.push(row);
      continue;
    }
    if (row.foldHead) {
      out.push({ fold: true, foldId: row.foldId, foldLength: row.foldLength, changeIndex: null });
    }
  }
  return out;
}

/**
 * Flags the last row a side contributed as having no closing newline. `matches`
 * picks the rows belonging to that side, since the unified view interleaves both.
 */
function markLastRow(rows, matches, shouldMark) {
  if (!shouldMark) return;
  for (let i = rows.length - 1; i >= 0; i--) {
    if (matches(rows[i])) {
      rows[i].noNewline = true;
      return;
    }
  }
}

function applyFolds(rows, ranges) {
  for (const row of rows) {
    row.foldId = null;
    row.foldHead = false;
    row.foldLength = 0;
  }
  ranges.forEach((range, index) => {
    const id = `fold-${index}`;
    for (let i = range.start; i < range.start + range.length; i++) {
      if (!rows[i]) continue;
      rows[i].foldId = id;
      rows[i].foldLength = range.length;
    }
    if (rows[range.start]) rows[range.start].foldHead = true;
  });
}

export function wordSegments(left, right) {
  const parts = Diff.diffWordsWithSpace(left, right);
  const leftSegments = [];
  const rightSegments = [];
  let common = 0;

  for (const part of parts) {
    if (part.added) {
      rightSegments.push({ text: part.value, changed: true });
    } else if (part.removed) {
      leftSegments.push({ text: part.value, changed: true });
    } else {
      common += part.value.trim().length;
      leftSegments.push({ text: part.value, changed: false });
      rightSegments.push({ text: part.value, changed: false });
    }
  }

  const shorter = Math.min(left.trim().length, right.trim().length);
  if (shorter === 0 || common / shorter < 0.3) return [null, null];
  return [leftSegments, rightSegments];
}

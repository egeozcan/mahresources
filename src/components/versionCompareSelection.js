/**
 * The resource page's version panel in Compare mode: which versions are ticked,
 * which boxes may still be ticked, and where "Compare Selected" goes.
 *
 * A Version Comparison is two versions of any type, or three to six images
 * (CONTEXT.md). A box is disabled when ticking it would break that, and the
 * panel says why. The image test is the compare page's own (the server passes
 * the image version numbers), so the panel cannot offer a set the page refuses.
 *
 * The link lists the versions by number, ascending: built from click order,
 * ticking the newer version first read every addition as a removal.
 *
 * @param {{ resourceId: number, versionNumbers: number[], imageVersionNumbers: number[] }} config
 */
const MAX_VERSIONS = 6;

export function versionCompareSelection({ resourceId, versionNumbers, imageVersionNumbers }) {
    const images = new Set(imageVersionNumbers);
    const fits = (numbers) =>
        numbers.length <= MAX_VERSIONS && (numbers.length <= 2 || numbers.every((n) => images.has(n)));
    return {
        compareMode: false,
        /** @type {number[]} */
        selected: [],

        open() {
            this.compareMode = true;
            // Opening Compare on a resource with exactly two versions ticks both
            this.selected = versionNumbers.length === 2 ? [...versionNumbers] : [];
        },
        close() {
            this.compareMode = false;
            this.selected = [];
        },
        toggleMode() {
            if (this.compareMode) this.close();
            else this.open();
        },
        isTicked(n) {
            return this.selected.includes(n);
        },
        canTick(n) {
            return this.isTicked(n) || fits([...this.selected, n]);
        },
        toggle(n) {
            if (this.isTicked(n)) this.selected = this.selected.filter((x) => x !== n);
            else if (this.canTick(n)) this.selected.push(n);
        },
        /** Why some box cannot be ticked, or '' when every one can */
        reason() {
            if (!this.compareMode) return '';
            const blocked = versionNumbers.filter((n) => !this.canTick(n));
            if (!blocked.length) return '';
            if (this.selected.length >= MAX_VERSIONS) return `Up to ${MAX_VERSIONS} versions can be compared at once.`;
            return 'Only images can be compared more than two at a time.';
        },
        valid() {
            return this.selected.length >= 2 && fits(this.selected);
        },
        href() {
            const sorted = [...this.selected].sort((a, b) => a - b);
            const rs = sorted.map((_, i) => `r${i + 1}=${resourceId}`);
            const vs = sorted.map((n, i) => `v${i + 1}=${n}`);
            return `/resource/compare?${[...rs, ...vs].join('&')}`;
        },
    };
}

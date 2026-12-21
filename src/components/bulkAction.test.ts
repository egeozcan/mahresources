import { describe, expect, it, vi } from 'vitest';
import { bulkAction, matchesActionFilters, isComparableImage } from './bulkAction.js';
import cases from './comparableImageCases.json';
import { replaceMRQLSort } from '../utils/mrqlListQuery.js';

describe('shared action eligibility', () => {
    it('uses the serialized resource category field for eligibility', () => {
        expect(matchesActionFilters({resourceCategoryId:7}, {category_ids:[7]})).toBe(true);
        expect(matchesActionFilters({resourceCategoryId:8}, {category_ids:[7]})).toBe(false);
    });
    it('requires every selected entity to match plugin filters', () => {
        const action = Object.assign(bulkAction({Min:1, Filters:{content_types:['image/png']}}), {
            $selection: {selectedIds:new Set([1,2]),selectedEntities:()=>[{ContentType:'image/png'},{ContentType:'application/pdf'}]},
        });
        expect(action.unavailableReason()).toContain('Every selected item');
        expect(action.reasonIsQuiet()).toBe(true);
        expect(matchesActionFilters({ContentType:'image/png'}, {content_types:['image/png']})).toBe(true);
        expect(matchesActionFilters({ContentType:'image/png'}, {content_types:['image/*']})).toBe(false);
        expect(matchesActionFilters({ContentType:''}, {content_types:['']})).toBe(false);
    });
    it('keeps Compare unavailable for three selections', () => {
        const action=Object.assign(bulkAction({Min:2,Max:2,Label:'Compare'}),{$selection:{selectedIds:new Set([1,2,3])}});
        expect(action.unavailableReason()).toContain('exactly 2');
        expect(action.reasonIsQuiet()).toBe(false);
    });
    it('keeps a count reason on the caption even when the filters would also fail', () => {
        const action = Object.assign(bulkAction({Min:1, Max:1, Label:'Open', Filters:{note_type_ids:[3]}}), {
            $selection: {selectedIds:new Set([1,2]),selectedEntities:()=>[{NoteTypeId:4},{NoteTypeId:4}]},
        });
        expect(action.unavailableReason()).toBe('Select exactly 1 item to open.');
        expect(action.reasonIsQuiet()).toBe(false);
    });
});

describe('resource Compare: two of anything, three to six images', () => {
    const resourceCompare = {ID:'compare', Label:'Compare', Entities:['resource'], Component:'/partials/bulkActions/compare.tpl', Min:2, Max:6};
    const withSelection = (declaration: object, entities: Array<{ID:number, ContentType?:string}>, known = entities) =>
        Object.assign(bulkAction(declaration), {$selection:{
            selectedIds:new Set(entities.map(e => e.ID)),
            selectedEntities:() => known,
        }});
    const png = (ID: number) => ({ID, ContentType:'image/png'});
    const pdf = (ID: number) => ({ID, ContentType:'application/pdf'});

    it('names the minimum when one is selected', () => {
        expect(withSelection(resourceCompare, [png(1)]).unavailableReason()).toBe('Select at least 2 items.');
    });
    it('allows two of any type', () => {
        expect(withSelection(resourceCompare, [png(1), pdf(2)]).unavailableReason()).toBe('');
    });
    it('allows three to six images', () => {
        expect(withSelection(resourceCompare, [1,2,3].map(png)).unavailableReason()).toBe('');
        expect(withSelection(resourceCompare, [1,2,3,4,5,6].map(png)).unavailableReason()).toBe('');
    });
    it('refuses seven', () => {
        expect(withSelection(resourceCompare, [1,2,3,4,5,6,7].map(png)).unavailableReason()).toBe('Select at most 6 items.');
    });
    it('refuses a non-image among three or more', () => {
        expect(withSelection(resourceCompare, [png(1), png(2), pdf(3)]).unavailableReason())
            .toBe('Only images can be compared more than two at a time.');
    });
    it('refuses when the selection details are missing', () => {
        expect(withSelection(resourceCompare, [1,2,3].map(png), [png(1), png(2)]).unavailableReason())
            .toBe('Selection details are unavailable.');
    });
    it('does not apply the image rule to group Compare', () => {
        const groupCompare = {ID:'compare', Label:'Compare', Entities:['group'], Min:2, Max:2};
        expect(withSelection(groupCompare, [{ID:1},{ID:2}]).unavailableReason()).toBe('');
    });
    it('navigates with every selected id in selection order', () => {
        const action = withSelection(resourceCompare, [png(9), png(4), png(7)]);
        const location = {href:''};
        vi.stubGlobal('window', {location});
        try {
            action.compare('resource');
        } finally {
            vi.unstubAllGlobals();
        }
        expect(location.href).toBe('/resource/compare?r1=9&r2=4&r3=7');
    });
});

describe('isComparableImage matches the compare page (shared cases)', () => {
    for (const [contentType, expected] of cases as Array<[string, boolean]>) {
        it(`${JSON.stringify(contentType)} is ${expected ? '' : 'not '}an image`, () => {
            expect(isComparableImage(contentType)).toBe(expected);
        });
    }
});

describe('MRQL list sorting', () => {
    it('preserves quoted keywords, parameters, and explicit bounds', () => {
        expect(replaceMRQLSort('name = "ORDER BY x LIMIT 8" AND tags = $tag ORDER BY created DESC LIMIT 100 OFFSET 20','name ASC'))
            .toBe('name = "ORDER BY x LIMIT 8" AND tags = $tag ORDER BY name ASC LIMIT 100 OFFSET 20');
    });
});

it('uses singular item for a one-item action', () => {
    const action = Object.assign(bulkAction({Min:1, Max:1, Label:'Open'}), {$selection:{selectedIds:new Set([1,2])}});
    expect(action.unavailableReason()).toBe('Select exactly 1 item to open.');
});

import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { selectorFormParameters } from './selectorFormParameters.js';
import { selectorRegistry } from '../selector/selectorRegistry';

const controls: Record<string, Array<{ value: string }>> = {};

describe('selector form parameters', () => {
    beforeEach(() => {
        for (const key of Object.keys(controls)) delete controls[key];
        vi.stubGlobal('document', {
            querySelectorAll: (query: string) => {
                const name = query.replace('input[name=', '').replace(']', '');
                return controls[name] || [];
            },
        });
    });

    afterEach(() => {
        vi.unstubAllGlobals();
    });

    test('reads the live control values on every call', () => {
        controls.RelationSideFrom = [{ value: '0' }];
        const read = () => selectorFormParameters({ RelationSide: 'RelationSideFrom' });

        expect(read()).toEqual({ RelationSide: '0' });

        controls.RelationSideFrom[0].value = '1';
        expect(read()).toEqual({ RelationSide: '1' });
    });

    test('the last control of a name wins, so a selected field still sends its empty control', () => {
        controls.GroupRelationTypeId = [{ value: '7' }, { value: '' }];

        expect(selectorFormParameters({ RelationTypeId: 'GroupRelationTypeId' }))
            .toEqual({ RelationTypeId: '' });
    });

    test('a control name that matches nothing contributes no parameter', () => {
        controls.RelationSideFrom = [{ value: '0' }];

        expect(selectorFormParameters({
            RelationTypeId: 'GroupRelationTypeId',
            RelationSide: 'RelationSideFrom',
        })).toEqual({ RelationSide: '0' });
    });

    describe('scoped to the form of scopeEl', () => {
        function makeForm(inputs: Record<string, string>) {
            const form = {} as any;
            form.querySelector = (query: string) => {
                const name = query.replace('input[name="', '').replace('"]', '');
                return name in inputs ? { value: inputs[name] } : null;
            };
            return form;
        }
        const scopeFor = (form: unknown) => ({ closest: (sel: string) => (sel === 'form' ? form : null) }) as unknown as Element;

        test('a selector field contributes its first selected ID as a string, and widens when empty', () => {
            const form = makeForm({});
            const ids: number[] = [7, 9];
            const stop = selectorRegistry.register(form, 'FromGroupId', {
                getRawValues: () => ids.map((ID) => ({ ID })),
                replaceRawValues: () => {},
                replaceByKeys: () => {},
                resolveExactLabels: async () => true,
            });
            const read = () => selectorFormParameters({ ForFromGroup: 'FromGroupId' }, scopeFor(form));

            expect(read()).toEqual({ ForFromGroup: '7' });
            ids.length = 0;
            expect(read()).toEqual({ ForFromGroup: '' });
            stop();
        });

        test('a plain input contributes its value and an absent control is omitted', () => {
            const form = makeForm({ RelationSideFrom: '0' });
            expect(selectorFormParameters({
                RelationSide: 'RelationSideFrom',
                RelationTypeId: 'GroupRelationTypeId',
            }, scopeFor(form))).toEqual({ RelationSide: '0' });
        });

        test('controls outside the scoped form are never read', () => {
            controls.RelationSideFrom = [{ value: 'outside' }];
            const form = makeForm({});
            expect(selectorFormParameters({ RelationSide: 'RelationSideFrom' }, scopeFor(form))).toEqual({});
        });

        test('a scope element outside any form reads nothing, not the document', () => {
            controls.RelationSideFrom = [{ value: '3' }];
            const scope = { closest: () => null } as unknown as Element;
            expect(selectorFormParameters({ RelationSide: 'RelationSideFrom' }, scope)).toEqual({});
        });

        test('without a scope element the document behaviour is kept', () => {
            controls.RelationSideFrom = [{ value: '3' }];
            expect(selectorFormParameters({ RelationSide: 'RelationSideFrom' })).toEqual({ RelationSide: '3' });
        });
    });
});

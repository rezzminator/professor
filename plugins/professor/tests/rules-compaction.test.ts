import { describe, expect, it } from 'vitest';
import { compactionStart, compactStartNamesLoop } from '../plugins/professor/src/rules-compaction.ts';

describe('compactStartNamesLoop', () => {
  it.each([
    ['2.1.329', false],
    ['2.1.330', true],
    ['2.1.331', true],
    ['2.1.330-dev', true],
    ['2.2.0', true],
    ['3.0.0', true],
    ['2.0.999', false],
    ['1.9.400', false],
    ['', false],
    [undefined, false],
    ['unknown', false],
  ])('%j names its loop: %s', (version, names) => {
    expect(compactStartNamesLoop(version)).toBe(names);
  });
});

describe('compactionStart', () => {
  it.each([
    ['a sub-agent its start names', 'a1', true, ['main', 'a1'], { loop: 'a1', compacting: ['main'] }],
    ['main, its start naming no sub-agent', undefined, true, ['a1'], { loop: 'main', compacting: ['a1'] }],
    ['main, seen twice, the oldest paired', undefined, true, ['main', 'a1', 'main'], { loop: 'main', compacting: ['a1', 'main'] }],
    ['a sub-agent named on an engine that names none', 'a1', false, [], { loop: 'a1', compacting: [] }],
    ['the one compaction seen, on an engine that names none', undefined, false, ['a1'], { loop: 'a1', compacting: [] }],
    ['a compaction not seen, on an engine that names none', undefined, false, [], { loop: undefined, unpaired: [], compacting: [] }],
    ['two overlapping, on an engine that names none', undefined, false, ['a1', 'main'], { loop: undefined, unpaired: ['a1', 'main'], compacting: [] }],
  ])('pairs %s', (_, agentId, names, compacting, expected) => {
    expect(compactionStart(agentId, names, compacting)).toEqual(expected);
  });
});

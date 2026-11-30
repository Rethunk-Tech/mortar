import { expect, test } from 'bun:test'
import { formatProblemReport, nothingToReport, whyKeysOf } from './problemReport.ts'

test('report counts problems by section, lists Why? keys, and includes the harmless count', () => {
  expect(
    formatProblemReport(
      [
        { title: 'Missing requirements', count: 2 },
        {
          title: 'Conflicts',
          count: 1,
          whyKeys: whyKeysOf([{ target: 'Portraits/Abigail', packId: 'Pack.A' }]),
          lines: ['SVE overlaps Portraits/Abigail'],
        },
        { title: 'Cleanup', count: 1, lines: ['Content Patcher: Not needed by any enabled mod'] },
        { title: 'Dismissed', count: 1, lines: ['Old overlap'] },
      ],
      'Harmless',
      3,
    ),
  ).toBe(
    [
      'Missing requirements: 2',
      'Conflicts: 1',
      '  Portraits/Abigail',
      '  SVE overlaps Portraits/Abigail',
      'Cleanup: 1',
      '  Content Patcher: Not needed by any enabled mod',
      'Dismissed: 1',
      '  Old overlap',
      'Harmless: 3',
    ].join('\n'),
  )
})

test('Why? keys fall back to pack id when the target is empty', () => {
  expect(
    whyKeysOf([
      { packId: 'Pack.A', target: '' },
      { packId: '', target: '' },
    ]),
  ).toEqual(['Pack.A'])
})

test('Copy report has nothing to copy only while every list is empty or no result is loaded', () => {
  const none = {
    loaded: true,
    sections: 0,
    cleanupRedundantCompat: 0,
    harmless: 0,
    slow: 0,
    fileConflicts: 0,
    replaced: 0,
  }
  expect(nothingToReport(none)).toBe(true)
  expect(nothingToReport({ ...none, loaded: false, slow: 2 })).toBe(true)
  for (const field of [
    'sections',
    'cleanupRedundantCompat',
    'harmless',
    'slow',
    'fileConflicts',
    'replaced',
  ] as const) {
    expect(nothingToReport({ ...none, [field]: 1 })).toBe(false)
  }
})

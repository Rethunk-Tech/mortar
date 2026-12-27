import { expect, test } from 'bun:test'
import { gridColumns, leftOutGroups } from './methods.ts'

test('left-out mods group by what would let them in, counted as mods', () => {
  const row = (reason: string, count: number, key?: string) => ({
    name: `${reason}-${count}`,
    reason,
    count,
    ...(key ? { key } : {}),
  })
  const groups = leftOutGroups(
    [
      row('off', 1),
      row('file', 2, 'nexus'),
      row('unknown', 1, 'nexus'),
      row('unknown', 1, 'github'),
      row('local', 0),
    ],
    (key) => key === 'nexus',
  )
  expect(groups.map((g) => [g.id, g.count])).toEqual([
    ['page', 3],
    ['local', 1],
    ['unknown', 1],
    ['off', 1],
  ])
})

test('gridColumns never leaves an orphan tile', () => {
  expect([1, 2, 3, 4, 5].map(gridColumns)).toEqual([1, 2, 3, 2, 3])
})

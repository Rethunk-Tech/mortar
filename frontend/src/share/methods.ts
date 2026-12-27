const MAX_COLUMNS = 3
const SQUARE_TILES = 4

// Columns that leave no lone tile on the last row: one row up to three tiles, 2x2 for four, 3 for five.
export const gridColumns = (tiles: number): number =>
  tiles === SQUARE_TILES ? 2 : Math.min(tiles, MAX_COLUMNS)

// Why mods are left out, by what would let them in; `page` ones only need their Nexus page named.
const LEFT_OUT = ['page', 'local', 'unknown', 'off', 'option', 'dev'] as const

export type LeftOutId = (typeof LEFT_OUT)[number]

type LeftOutRow = { key?: string; name: string; reason: string; count: number }

export type LeftOutGroup = { id: LeftOutId; count: number; rows: LeftOutRow[] }

const groupOf = (row: LeftOutRow, canSetPage: (key: string | undefined) => boolean): LeftOutId => {
  if (row.reason === 'file' || row.reason === 'unknown') {
    return canSetPage(row.key) ? 'page' : 'unknown'
  }
  return LEFT_OUT.find((id) => id === row.reason) ?? 'unknown'
}

// Counts mods, as the profile's own count does; an archive with no mod in it counts as itself.
export function leftOutGroups(
  leftOut: readonly LeftOutRow[],
  canSetPage: (key: string | undefined) => boolean,
): LeftOutGroup[] {
  return LEFT_OUT.map((id) => {
    const rows = leftOut.filter((row) => groupOf(row, canSetPage) === id)
    return { id, rows, count: rows.reduce((n, row) => n + row.count, 0) || rows.length }
  }).filter((group) => group.rows.length > 0)
}

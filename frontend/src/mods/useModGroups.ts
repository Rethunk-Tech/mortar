import { sameValue } from '@rethunk/react-load-hooks'
import { useEffect, useMemo, useRef, useState } from 'react'
import type {
  Mod,
  Profile,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/models.ts'
import { useProfileLoader, useProfiles } from '../profiles/store.ts'
import { useSettings } from '../settings/store.ts'
import { reportUnexpected } from '../toasts/report.ts'
import { useCustomCategories } from './customCategories.ts'
import {
  customCategoryById,
  groupSorted,
  hiddenByAncestor,
  installedNames,
  loadCollapsed,
  rowGroupKey,
  sanitizeListGroupBy,
} from './group.ts'
import { compareListRows, MANUAL_SORT, sanitizeListSort } from './listColumns.ts'
import { NONE as FACTS_NONE, useProfileModFacts } from './listFigures.ts'
import {
  NONE as ROW_NONE,
  toListRows,
  useEntrySizes,
  usePackageOverrides,
  useStartupCosts,
} from './listRows.ts'
import { modId, modStatusProblem, nexusIdOf, updateFor } from './lookup.ts'
import { manualRank } from './manualOrderLogic.ts'
import { foldLibraries, nestImplicit } from './nestImplicit.ts'
import { primeDetails, useGameNexusDetails } from './nexusDetails.ts'
import { useMods } from './store.ts'
import { useUpdates } from './updates.ts'

// The list's and the cards' rows, grouped and sorted. With nested, an implicit mod sits beneath the first mod that
// requires it; with fold, it rides on that mod's card instead of having a row of its own.
export function buildModGroups(
  mods: Mod[],
  profile: Profile,
  data: Parameters<typeof toListRows>[2],
  view: {
    groupBy: Parameters<typeof groupSorted>[1]
    sort: Parameters<typeof compareListRows>[2]
    problems: Parameters<typeof modStatusProblem>[0]
    updates: Parameters<typeof updateFor>[0]
    nested?: boolean
    fold?: boolean
  },
) {
  const names = installedNames(mods)
  const rank = manualRank(profile.modOrder)
  const built = groupSorted(
    toListRows(mods, profile, data),
    view.groupBy,
    (row) =>
      rowGroupKey(view.groupBy, row, {
        hasProblem: modStatusProblem(view.problems, row.mod),
        hasUpdate: Boolean(updateFor(view.updates, row.mod, profile)),
        names,
        customById: data.customById,
      }),
    (a, b) => compareListRows(a, b, view.sort, rank),
  )
  // A hand-arranged order is the player's own: nesting would lift a library back above the row it was dragged past,
  // so the list would not show the order the drag saved.
  if (!view.nested || view.sort.column === MANUAL_SORT) {
    return built
  }
  return view.fold ? foldLibraries(nestImplicit(built)) : nestImplicit(built)
}

// The per-mod data sets (facts, startup costs, package wins) each redraw every row when they arrive, so on a profile's
// first open they are held at their empty value until all expected ones have arrived, or the cap passes so a slow or
// failing one never blocks the list. Once released, a later change to one set applies on its own.
const ARRIVAL_CAP_MS = 400
export function holdArrivals<T extends readonly unknown[]>(
  current: T,
  empty: T,
  expected: readonly boolean[],
  released: boolean,
): { out: T; released: boolean } {
  if (released || current.every((v, i) => !expected[i] || v !== empty[i])) {
    return { out: current, released: true }
  }
  return { out: empty, released: false }
}

function useArrivals<T extends readonly unknown[]>(
  scope: string,
  current: T,
  empty: T,
  expected: readonly boolean[],
): T {
  const releasedFor = useRef('')
  const [, tick] = useState(0)
  const r = holdArrivals(current, empty, expected, releasedFor.current === scope)
  if (r.released) {
    releasedFor.current = scope
  }
  const held = !r.released
  useEffect(() => {
    if (!held) {
      return
    }
    const timer = setTimeout(() => {
      releasedFor.current = scope
      tick((n) => n + 1)
    }, ARRIVAL_CAP_MS)
    return () => clearTimeout(timer)
  }, [held, scope])
  return r.out
}

// buildModGroups by the user's settings, rebuilt only when an input changes.
// With fold, a nested implicit mod rides on the card of the mod that needs it instead of having a row of its own.
export function useModGroups(mods: Mod[], profile: Profile, fold = false) {
  const groupBy = useListGroupBy()
  const listSortColumn = useSettings((s) => s.listSortColumn)
  const listSortDir = useSettings((s) => s.listSortDir)
  const sort = useMemo(
    () => sanitizeListSort(listSortColumn ?? '', listSortDir ?? ''),
    [listSortColumn, listSortDir],
  )
  const gameId = useProfiles((s) => s.game?.id) ?? ''
  const [collapsed, setCollapsed] = useState<Record<string, boolean>>(() => loadCollapsed(gameId))
  // Another game's groups load as the game changes, during render: an effect would first draw them for the old game,
  // and on mount would set a fresh copy of the state just loaded.
  const [collapsedFor, setCollapsedFor] = useState(gameId)
  if (collapsedFor !== gameId) {
    setCollapsedFor(gameId)
    setCollapsed(loadCollapsed(gameId))
  }
  const byId = useGameNexusDetails(gameId)
  const customCategories = useCustomCategories((s) => s.categories)
  const customById = useMemo(() => customCategoryById(customCategories), [customCategories])
  const sizes = useEntrySizes()
  const deploy = useProfiles((s) => s.game?.deploy) ?? ''
  const [costs, wins, facts] = useArrivals(
    `${gameId}/${profile.id}`,
    [
      useStartupCosts(gameId, profile.id),
      usePackageOverrides(gameId, profile, deploy),
      useProfileModFacts(gameId, profile),
    ] as const,
    [ROW_NONE, ROW_NONE, FACTS_NONE] as const,
    [true, deploy === 'profile', true],
  )
  const problems = useMods((s) => s.problems)
  const updates = useUpdates((s) => s.updates)
  const nested = useSettings((s) => s.implicitModsView) === 'nested'
  const nexusIds = mods
    .map((m) => nexusIdOf(profile, m))
    .filter((id) => id > 0)
    .sort((a, b) => a - b)
    .join(',')
  useEffect(() => {
    primeDetails(gameId, nexusIds === '' ? [] : nexusIds.split(',').map(Number)).catch(
      reportUnexpected,
    )
  }, [gameId, nexusIds])
  const groups = useMemo(
    () =>
      buildModGroups(
        mods,
        profile,
        { byId, customById, sizes, costs, wins, facts },
        { groupBy, sort, problems, updates, nested, fold },
      ),
    [
      mods,
      profile,
      byId,
      groupBy,
      problems,
      updates,
      customById,
      sort,
      sizes,
      costs,
      wins,
      facts,
      nested,
      fold,
    ],
  )
  // Rows are memoised on this list's identity, so an unchanged order keeps the previous array.
  const lastIds = useRef<string[]>([])
  const orderedIds = useMemo(() => {
    // The rows a shift-click range can span are the visible ones, so a collapsed group's mods are left out.
    const next = groups
      .filter(
        (g) =>
          groupBy === 'none' ||
          (collapsed[g.key] !== true &&
            !(groupBy === 'group' && hiddenByAncestor(collapsed, g.key))),
      )
      .flatMap((g) => g.items.map((r) => modId(r.mod)))
    if (sameValue(next, lastIds.current)) {
      return lastIds.current
    }
    lastIds.current = next
    return next
  }, [groups, groupBy, collapsed])
  return { groupBy, sort, gameId, collapsed, setCollapsed, groups, orderedIds }
}

/** The loader of a game whose mods are loose files, where one download is cut into an entry per file. */
export const FOLDER_LOADER = 'folder'

// The saved grouping, or Status when the profile's loader has nothing to group by that way: Framework without
// framework mods, Download for a loader whose downloads are not cut into files.
export function useListGroupBy() {
  const saved = sanitizeListGroupBy(useSettings((s) => s.listGroupBy))
  const loader = useProfileLoader()
  if (saved === 'framework' && !(loader?.frameworks ?? false)) {
    return 'status'
  }
  return saved === 'download' && loader?.id !== FOLDER_LOADER ? 'status' : saved
}

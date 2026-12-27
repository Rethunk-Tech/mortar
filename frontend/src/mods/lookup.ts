import type {
  AssetConflict,
  SettingHint,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/framework/models.ts'
import type {
  Broken,
  Copy,
  Damaged,
  DeprecatedPackage,
  Duplicate,
  LoadFailure,
  LongPath,
  Missing,
  PluginClash,
  Result,
  RunError,
  Update,
  UpdatesResult,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/problems/models.ts'
import type {
  Mod,
  Profile,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/models.ts'
import { sourceLabel } from '../brand/sources/sourceLabel.ts'
import { gamePrefs } from '../settings/gamePrefs.ts'
import { useSettings } from '../settings/store.ts'
import { idKey } from './dependents.ts'
import type { ConflictGroup } from './fileConflicts.ts'
import { offersNexusDownload } from './nexusMark.ts'
import { assetRows, isInfoRow } from './problemGroups.ts'
import { MUST_FIX_COMPAT } from './problemSection.ts'

type Entry = NonNullable<Profile['entries']>[number]

// Every mod row asks for its entry, so a profile's entries are indexed once; a new profile object is a new index.
const entryIndex = new WeakMap<Entry[], Map<string, Entry>>()

// Every mod row and card filters the profile's problems, so they are built once per check result.
const problemsCache = new WeakMap<Result, Problem[]>()

const buildProblems = (result: Result): Problem[] => [
  ...(result.duplicates ?? []).map((duplicate): Problem => ({ kind: 'duplicate', duplicate })),
  ...(result.broken ?? []).map((broken): Problem => ({ kind: 'broken', broken })),
  ...(result.missing ?? []).map((missing): Problem => ({ kind: 'missing', missing })),
  // Cosmetic conflicts are listed on the Problems tab only; they are never a problem to count or fix.
  ...assetRows((result.assetConflicts ?? []).filter((asset) => !asset.cosmetic)).filter(
    (row): row is Extract<Problem, { kind: 'asset' }> => row.kind === 'asset',
  ),
  ...(result.runErrors ?? []).map((runError): Problem => ({ kind: 'runError', runError })),
  ...(result.loadFailures ?? []).map(
    (loadFailure): Problem => ({ kind: 'loadFailure', loadFailure }),
  ),
  ...(result.settings ?? []).map((setting): Problem => ({ kind: 'setting', setting })),
  ...(result.damaged ?? []).map((damaged): Problem => ({ kind: 'damaged', damaged })),
  ...(result.longPaths ?? []).map((longPath): Problem => ({ kind: 'longPath', longPath })),
  ...(result.deprecated ?? []).map((deprecated): Problem => ({ kind: 'deprecated', deprecated })),
  ...(result.pluginClashes ?? []).map(
    (pluginClash): Problem => ({ kind: 'pluginClash', pluginClash }),
  ),
]

// Optional listed requirements, outside requirements and versions that cannot be compared are informational: the
// server's Count leaves them out.
const countsAsMissing = (m: Missing): boolean =>
  !(m.optional || m.external || m.reason === 'unknown')

// A plugin that loaded and then threw still ran, and so did a run that did not crash: shown, not counted.
const counts = (p: Problem): boolean =>
  (p.kind !== 'missing' || countsAsMissing(p.missing)) &&
  (p.kind !== 'broken' ||
    (p.broken.status !== 'smapi-unknown' && p.broken.status !== 'game-unknown')) &&
  (p.kind !== 'loadFailure' || !p.loadFailure.ran) &&
  (p.kind !== 'runError' || p.runError.severe)
const mustFix = (p: Problem): boolean =>
  p.kind === 'fileConflict' ||
  (counts(p) && (p.kind === 'missing' || p.kind === 'asset' || !isInfoRow(p)))

export const siblingsOf = (mods: Mod[], mod: Mod) =>
  mods.filter((m) => m.key === mod.key && m.id !== mod.id)

export const entryOf = (profile: Profile | null | undefined, key: string): Entry | undefined => {
  const entries = profile?.entries
  if (!entries) {
    return
  }
  let index = entryIndex.get(entries)
  if (!index) {
    index = new Map()
    for (const e of entries) {
      if (!index.has(e.key)) {
        index.set(e.key, e)
      }
    }
    entryIndex.set(entries, index)
  }
  return index.get(key)
}

export const sourceKind = (profile: Profile, mod: Mod) =>
  entryOf(profile, mod.key)?.source.kind ?? ''

/** A mod added from a file or folder: no site updates it, so the card and list views mark it unless turned off. */
export const useLocalMark = (profile: Profile, mod: Mod): boolean => {
  const on = useSettings((s) => s.markLocalMods !== false)
  return on && sourceKind(profile, mod) === 'local'
}

// The Nexus mod ID a mod was installed from, or 0 for any other source.
export const nexusIdOfEntry = (entry: Entry | undefined) =>
  entry?.source?.kind === 'nexus' ? (entry.source.modId ?? 0) : 0

export const nexusIdOf = (profile: Profile, mod: Mod) => nexusIdOfEntry(entryOf(profile, mod.key))

export const kindLabel = (
  kind: string,
  labels: { archive: string; nexus: string; github: string; thunderstore: string },
) => {
  switch (kind) {
    case 'local':
      return labels.archive
    case 'nexus':
      return labels.nexus
    case 'github':
      return labels.github
    case 'thunderstore':
      return labels.thunderstore
    default:
      return sourceLabel(kind)
  }
}

// A mod is told apart by its entry too, since two entries can hold the same UniqueID.
export const modId = (mod: Pick<Mod, 'key' | 'id'>) => `${mod.key}/${mod.id}`

// parseModId reads modId back; entry keys hold no '/', so the first one ends the key.
export const parseModId = (text: string): Pick<Mod, 'key' | 'id'> | null => {
  const cut = text.indexOf('/')
  return cut < 0 ? null : { key: text.slice(0, cut), id: text.slice(cut + 1) }
}

// Showing the mod already open keeps what the panel loaded: it will not load again, since the mod is unchanged.
export const reshow = <E extends { id: string }>(
  s: { detailId: string; extras: E | null },
  mod: Pick<Mod, 'key' | 'id'> | null,
) => {
  const detailId = mod ? modId(mod) : ''
  return { detailId, extras: detailId === s.detailId ? s.extras : null }
}

export type Problem =
  | { kind: 'broken'; broken: Broken }
  | { kind: 'missing'; missing: Missing }
  | { kind: 'duplicate'; duplicate: Duplicate }
  // siblings are conflicts between the same mods on other assets, shown and dismissed with this one.
  | { kind: 'asset'; asset: AssetConflict; siblings?: AssetConflict[] }
  | { kind: 'runError'; runError: RunError }
  | { kind: 'loadFailure'; loadFailure: LoadFailure }
  | { kind: 'setting'; setting: SettingHint }
  | { kind: 'damaged'; damaged: Damaged }
  | { kind: 'longPath'; longPath: LongPath }
  | { kind: 'fileConflict'; fileConflict: ConflictGroup }
  | { kind: 'pluginClash'; pluginClash: PluginClash }
  | { kind: 'deprecated'; deprecated: DeprecatedPackage }

const fileConflictProblems = (groups: readonly ConflictGroup[]): Problem[] =>
  groups.map((fileConflict) => ({ kind: 'fileConflict' as const, fileConflict }))

export const problemsOf = (
  result: Result | null,
  fileConflicts: readonly ConflictGroup[] = [],
): Problem[] => {
  const extra = fileConflictProblems(fileConflicts)
  if (!result) {
    return extra
  }
  let problems = problemsCache.get(result)
  if (!problems) {
    problems = buildProblems(result)
    problemsCache.set(result, problems)
  }
  return extra.length === 0 ? problems : [...problems, ...extra]
}

export const entryHasDrift = (result: Result | null, key: string): boolean =>
  (result?.drift ?? []).some((d) => d.kind !== 'unknown' && d.key === key)

export const modStatusProblem = (result: Result | null, mod: Mod): boolean =>
  problemsOf(result).some((p) => concerns(p, mod)) || entryHasDrift(result, mod.key)

export const sameId = (a: string, b: string) => idKey(a) === idKey(b)

// Rows subscribe to their mod by id or key, and a framework's list runs to hundreds of rows, so the mods are indexed
// once per list (the first mod wins, as find did); a new list is a new index.
const modIndexes = new WeakMap<
  readonly Mod[],
  { byId: Map<string, Mod>; byKey: Map<string, Mod> }
>()

function modIndex(mods: readonly Mod[]) {
  let index = modIndexes.get(mods)
  if (!index) {
    index = { byId: new Map(), byKey: new Map() }
    for (const m of mods) {
      if (!index.byId.has(idKey(m.id))) {
        index.byId.set(idKey(m.id), m)
      }
      if (!index.byKey.has(m.key)) {
        index.byKey.set(m.key, m)
      }
    }
    modIndexes.set(mods, index)
  }
  return index
}

export const modById = (mods: readonly Mod[], id: string): Mod | undefined =>
  modIndex(mods).byId.get(idKey(id))

export const modByKey = (mods: readonly Mod[], key: string): Mod | undefined =>
  modIndex(mods).byKey.get(key)

// A card is flagged for a broken mod, for each copy of a duplicate, and for the dependent of a missing dependency.
export function concerns(p: Problem, mod: Mod): boolean {
  if (p.kind === 'broken') {
    const named = p.broken.cycle?.length ? p.broken.cycle : [p.broken]
    return named.some((m) => m.key === mod.key && sameId(m.id, mod.id))
  }
  if (p.kind === 'duplicate') {
    return (
      sameId(p.duplicate.id, mod.id) && (p.duplicate.copies ?? []).some((c) => c.key === mod.key)
    )
  }
  if (p.kind === 'asset') {
    return (p.asset.packIds ?? []).some((id) => sameId(id, mod.id))
  }
  if (p.kind === 'runError') {
    return p.runError.key === mod.key && sameId(p.runError.id, mod.id)
  }
  if (p.kind === 'loadFailure') {
    return p.loadFailure.key !== '' && p.loadFailure.key === mod.key
  }
  if (p.kind === 'setting') {
    return p.setting.key === mod.key && sameId(p.setting.id, mod.id)
  }
  if (p.kind === 'damaged') {
    return p.damaged.key === mod.key
  }
  if (p.kind === 'longPath') {
    return p.longPath.key === mod.key
  }
  if (p.kind === 'deprecated') {
    return p.deprecated.key === mod.key
  }
  if (p.kind === 'pluginClash') {
    return (p.pluginClash.copies ?? []).some((c) => c.key === mod.key)
  }
  if (p.kind === 'fileConflict') {
    return p.fileConflict.winner === mod.key || p.fileConflict.beaten.includes(mod.key)
  }
  return sameId(p.missing.dependentId, mod.id)
}

// The copy to keep unless the user picks another: the newest, and among equals the Nexus-sourced one.
export function preselect(copies: Copy[]): string {
  const newest = copies.filter((c) => c.newest)
  const pool = newest.length > 0 ? newest : copies
  return (pool.find((c) => c.nexus) ?? pool[0])?.key ?? ''
}

export function nexusKeepKey(copies: Copy[]): string | null {
  const nexus = copies.filter((c) => c.nexus)
  return nexus.length === 1 ? (nexus[0]?.key ?? null) : null
}

export const missingCount = (result: Result | null): number =>
  (result?.missing ?? []).filter(countsAsMissing).length

// The one count the Problems chip, the sidebar badge, Home and the badges share: only what the player has to fix. Not
// counted: the FOOTER_SECTIONS kinds, cosmetic asset conflicts, info rows (advice, a listed or
// deprecated note, but a non-cosmetic file conflict always counts), drift, and SMAPI compatibility advice other than a mod marked broken.
export const problemCount = (
  result: Result | null,
  fileConflicts: readonly ConflictGroup[] = [],
): number =>
  problemsOf(result, fileConflicts).filter(mustFix).length +
  (result?.compat ?? []).filter((c) => MUST_FIX_COMPAT.has(c.status)).length

export const offersUpdate = (
  entry: { pinned?: boolean; skipVersion?: string; skipSources?: string[] | null } | undefined,
  newer: string,
  source = '',
): boolean => {
  if (!newer || entry?.pinned) {
    return false
  }
  if (source !== '' && (entry?.skipSources ?? []).includes(source)) {
    return false
  }
  const skip = entry?.skipVersion ?? ''
  return skip === '' || skip !== newer
}

export const visibleUpdates = (result: UpdatesResult | null, profile?: Profile | null): Update[] =>
  (result?.updates ?? []).filter((u) => {
    if (gamePrefs(useSettings.getState()).smapiBuilds === 'never' && u.unofficial) {
      return false
    }
    return offersUpdate(entryOf(profile, u.key), u.version, u.source)
  })

export const listedAgainstNexus = (
  u: Update,
  page?: { status?: string; available?: boolean },
): boolean => {
  if (u.nexusId > 0 && page && !offersNexusDownload(page.status, page.available)) {
    return false
  }
  return true
}

export const updatesForReview = (
  result: UpdatesResult | null,
  profile?: Profile | null,
  details: Record<
    number,
    { details?: { page?: { status?: string; available?: boolean } } } | undefined
  > = {},
): Update[] =>
  visibleUpdates(result, profile).filter((u) =>
    listedAgainstNexus(u, details[u.nexusId]?.details?.page),
  )

/** An update Mortar can queue. A pickFile update has no file that supersedes the installed one on its Nexus page,
 * so the user picks it there. */
export const installableUpdate = (u: Update): boolean =>
  !(u.pickFile || u.notDistributable) &&
  (!u.unofficial || gamePrefs(useSettings.getState()).smapiBuilds === 'include') &&
  (u.githubRepo !== '' || u.nexusId > 0 || Boolean(u.package))

/** The mod's update that "Update in all profiles" can queue: an unqueueable one (no Nexus file, repo or package)
 * would reach the queue with no mod to download. */
export const installableUpdateOf = (updates: readonly Update[], id: string): Update | undefined =>
  updates.find((u) => sameId(u.id, id) && installableUpdate(u))

export const updateCount = (
  result: UpdatesResult | null,
  profile?: Profile | null,
  details?: Record<
    number,
    { details?: { page?: { status?: string; available?: boolean } } } | undefined
  >,
): number => updatesForReview(result, profile, details).length

// The update the review offers for this very copy of a mod: updateFor's, unless its Nexus page is hidden or removed.
export const offeredUpdateFor = (
  result: UpdatesResult | null,
  mod: Pick<Mod, 'key' | 'id'>,
  profile?: Profile | null,
  details: Record<
    number,
    { details?: { page?: { status?: string; available?: boolean } } } | undefined
  > = {},
): Update | undefined =>
  updatesForReview(result, profile, details).find((u) => u.key === mod.key && sameId(u.id, mod.id))

// The update SMAPI's API suggests for this very copy of a mod, if any.
export const updateFor = (
  result: UpdatesResult | null,
  mod: Pick<Mod, 'key' | 'id'>,
  profile?: Profile | null,
): Update | undefined =>
  visibleUpdates(result, profile).find((u) => u.key === mod.key && sameId(u.id, mod.id))

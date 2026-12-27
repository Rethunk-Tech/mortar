import type {
  Group,
  Info,
  Mod,
  Preview,
  Problem,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/sharesvc/models.ts'

const WARN_AT = 0.8
const SOURCE_SITE_NEXUS = 'nexus'

const downloads = (state: ModState) =>
  state === 'download' || state === 'dependency' || state === 'later'

// The bindings type a Go slice as nullable; the dialogs work with lists.
type ShownGroup = Omit<Group, 'mods'> & { mods: string[] }
export type ShownInfo = Omit<Info, 'groups' | 'leftOut'> & {
  groups: ShownGroup[]
  leftOut: NonNullable<Info['leftOut']>
}
export type ShownPreview = Omit<Preview, 'mods' | 'problems'> & { mods: Mod[]; problems: Problem[] }

export const shownInfo = (i: Info): ShownInfo => ({
  ...i,
  groups: (i.groups ?? []).map((g) => ({ ...g, mods: g.mods ?? [] })),
  leftOut: i.leftOut ?? [],
})

export const shownPreview = (p: Preview): ShownPreview => ({
  ...p,
  mods: p.mods ?? [],
  problems: p.problems ?? [],
})

export function missingModName(
  id: string,
  mods: readonly { name: string; ids?: string[] | null }[],
): string | undefined {
  return mods.find((m) => (m.ids ?? []).includes(id))?.name
}

// About how many mods fit a link under Discord's limit (measured: 498 characters for 50 mods, 1,630 for 200).
export const SUGGEST_FILE_AT = 240

export type MeterLevel = 'ok' | 'warn' | 'over'

// How full the link is against the message limit; the bar stops at full while the level says it went over.
export function meter(length: number, limit: number): { ratio: number; level: MeterLevel } {
  const ratio = limit > 0 ? length / limit : 0
  let level: MeterLevel = 'ok'
  if (ratio > 1) {
    level = 'over'
  } else if (ratio > WARN_AT) {
    level = 'warn'
  }
  return { ratio: Math.min(1, ratio), level }
}

export const suggestFile = (count: number, tooLarge: boolean): boolean =>
  tooLarge || count > SUGGEST_FILE_AT

export const MOD_STATES = ['installed', 'download', 'dependency', 'later', 'unavailable'] as const

export type ModState = (typeof MOD_STATES)[number]

export const isModState = (s: string): s is ModState => MOD_STATES.some((x) => x === s)

export type Summary = {
  counts: Record<ModState, number>
  // Mods the profile ends up with, installed or queued.
  total: number
  // Mods the import would queue.
  toImport: number
  // Of those, the ones that come from Nexus, which need a signed-in account.
  fromNexus: number
  sizeKb: number
}

// Counts what the import would do, leaving out the mods the user unticked.
export function summarize(mods: readonly Mod[], excluded: ReadonlySet<string>): Summary {
  const s: Summary = {
    counts: { installed: 0, download: 0, dependency: 0, later: 0, unavailable: 0 },
    total: 0,
    toImport: 0,
    fromNexus: 0,
    sizeKb: 0,
  }
  for (const m of mods) {
    if (isModState(m.state) && (m.state === 'unavailable' || !excluded.has(m.key))) {
      s.counts[m.state] += 1
      s.total += m.state === 'unavailable' ? 0 : 1
      if (downloads(m.state)) {
        s.toImport += 1
        s.sizeKb += m.sizeKb
        s.fromNexus += m.site === SOURCE_SITE_NEXUS ? 1 : 0
      }
    }
  }
  return s
}

/** A mod with something wrong, once, however many problems name it. */
export type ProblemMod = {
  key: string
  name: string
  mod?: Mod | undefined
  problems: Problem[]
  // False when there is nothing to import, so there is no choice to offer.
  importable: boolean
}

// Notes about the whole import rather than about one mod.
export const isNote = (p: Problem) => p.kind === 'free' || p.kind === 'unconfirmed'

export function problemMods({
  mods,
  problems,
}: Pick<ShownPreview, 'mods' | 'problems'>): ProblemMod[] {
  const byKey = new Map(mods.map((m) => [m.key, m]))
  const out = new Map<string, ProblemMod>()
  const add = (key: string, name: string) => {
    const mod = byKey.get(key)
    const row = out.get(key) ?? {
      key,
      name: mod?.name ?? name,
      mod,
      problems: [],
      importable: mod !== undefined && mod.state !== 'unavailable' && mod.filesFrom !== 'code',
    }
    out.set(key, row)
    return row
  }
  for (const p of problems.filter((x) => !isNote(x))) {
    add(p.key || p.name, p.name).problems.push(p)
  }
  for (const m of mods.filter((x) => x.state === 'unavailable')) {
    add(m.key, m.name)
  }
  return [...out.values()]
}

/** The mods left out until the player ticks them: importable, but with a problem. */
export const leftOutAtFirst = (preview: ShownPreview): Set<string> =>
  new Set(
    problemMods(preview)
      .filter((row) => row.importable)
      .map((row) => row.key),
  )

export type Carried = 'notes' | 'configFiles' | 'problemChoices'

// What a received share carries besides its mods, in the order the preview lists it.
export function carriedBy(p: { notes: string; settings: number; choices: number }): Carried[] {
  const out: Carried[] = []
  if (p.notes.trim() !== '') {
    out.push('notes')
  }
  if (p.settings > 0) {
    out.push('configFiles')
  }
  if (p.choices > 0) {
    out.push('problemChoices')
  }
  return out
}

// A mod that travelled as an itch.io page alone: the receiver opens the page and saves the file there.
export function needsItchFile(mod: { site: string; reason?: string }): boolean {
  return mod.site === 'itch' && mod.reason === 'itch'
}

// A CurseForge file the receiver cannot download until they have a CurseForge key: its page is the way to fetch it.
export function needsCurseForgeKey(mod: { site: string; reason?: string }): boolean {
  return mod.site === 'curseforge' && mod.reason === 'curseforge-key'
}

// A mod.io file the receiver cannot download until they sign in to mod.io in Settings › Accounts.
export function needsModioToken(mod: { site: string; reason?: string }): boolean {
  return mod.site === 'modio' && mod.reason === 'modio-token'
}

// A mod that travelled as a Patreon post alone: the receiver opens the post and saves the file there.
export function needsPatreonFile(mod: { site: string; reason?: string }): boolean {
  return mod.site === 'patreon' && mod.reason === 'patreon'
}

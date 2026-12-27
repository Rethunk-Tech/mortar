import { expect, test } from 'bun:test'
import type { Mod } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/sharesvc/models.ts'
import {
  carriedBy,
  leftOutAtFirst,
  meter,
  missingModName,
  problemMods,
  SUGGEST_FILE_AT,
  shownInfo,
  shownPreview,
  suggestFile,
  summarize,
} from './logic.ts'

const mod = (key: string, state: string, sizeKb: number, site = 'nexus'): Mod => ({
  key,
  site,
  name: key,
  author: '',
  version: '',
  state,
  reason: '',
  modId: 0,
  fileId: 0,
  repo: '',
  tag: '',
  asset: '',
  pageUrl: '',
  sizeKb,
  different: false,
  unverified: false,
  ids: [],
  enabled: true,
})

test('the meter fills up to the limit and warns before it', () => {
  expect(meter(498, 2000)).toEqual({ ratio: 0.249, level: 'ok' })
  expect(meter(1600, 2000).level).toBe('ok')
  expect(meter(1630, 2000).level).toBe('warn')
  expect(meter(2000, 2000)).toEqual({ ratio: 1, level: 'warn' })
  expect(meter(2400, 2000)).toEqual({ ratio: 1, level: 'over' })
  expect(meter(10, 0).ratio).toBe(0)
})

test('a file is suggested past about 240 mods or when the link cannot be made', () => {
  expect(suggestFile(SUGGEST_FILE_AT, false)).toBe(false)
  expect(suggestFile(SUGGEST_FILE_AT + 1, false)).toBe(true)
  expect(suggestFile(3, true)).toBe(true)
})

test('summary counts each state, sums only what downloads and skips unticked mods', () => {
  const mods = [
    mod('a', 'installed', 500),
    mod('b', 'download', 2048),
    mod('c', 'download', 1024, 'github'),
    mod('d', 'dependency', 512),
    mod('e', 'later', 0),
    mod('f', 'unavailable', 0),
    mod('g', 'download', 4096),
    mod('h', 'unknown state', 9),
  ]
  const s = summarize(mods, new Set(['g']))
  expect(s.counts).toEqual({ installed: 1, download: 2, dependency: 1, later: 1, unavailable: 1 })
  expect(s.total).toBe(5)
  expect(s.toImport).toBe(4)
  expect(s.fromNexus).toBe(3)
  expect(s.sizeKb).toBe(2048 + 1024 + 512)
  // An unavailable mod is never importable, so unticking it changes nothing.
  expect(summarize(mods, new Set(['f'])).counts.unavailable).toBe(1)
})

test('a mod with problems is listed once and left out only when it could be imported', () => {
  const problem = (kind: string, key: string) => ({
    kind,
    key,
    name: key,
    detail: '',
    url: '',
    site: '',
  })
  const preview = shownPreview({
    ...JSON.parse('{"name":"x"}'),
    mods: [mod('a', 'installed', 0), mod('b', 'download', 1), mod('c', 'unavailable', 0)],
    problems: [
      problem('broken', 'b'),
      problem('missing', 'b'),
      problem('removed', 'c'),
      problem('free', ''),
    ],
  })
  expect(problemMods(preview).map((r) => [r.key, r.problems.length, r.importable])).toEqual([
    ['b', 2, true],
    ['c', 1, false],
  ])
  expect(leftOutAtFirst(preview)).toEqual(new Set(['b']))
})

// Go writes a nil slice as null, whatever the generated types say.
test('null lists from Go become empty lists', () => {
  const info = shownInfo(
    JSON.parse('{"groups":[{"source":"nexus","count":0,"mods":null}],"leftOut":null}'),
  )
  expect(info.groups).toEqual([{ source: 'nexus', count: 0, mods: [] }])
  expect(info.leftOut).toEqual([])
  const preview = shownPreview(JSON.parse('{"name":"x","mods":null,"problems":null}'))
  expect(preview.mods).toEqual([])
  expect(preview.problems).toEqual([])
})

test('missing mods list a known name and keep the UniqueID for the title', () => {
  const mods = [{ name: 'Content Patcher', ids: ['Pathoschild.ContentPatcher'] }]
  expect(missingModName('Pathoschild.ContentPatcher', mods)).toBe('Content Patcher')
  expect(missingModName('Unknown.Mod', mods)).toBeUndefined()
})

test('shownInfo keeps the mod count the service reports', () => {
  const info = shownInfo({
    name: 'p',
    web: '',
    app: '',
    length: 0,
    limit: 0,
    count: 2,
    mods: 3,
    paired: 1,
    tooLarge: false,
    groups: [
      { source: 'nexus', count: 1, mods: ['A', 'B'] },
      { source: 'github', count: 1, mods: ['C'] },
    ],
    leftOut: null,
  })
  expect(info.mods).toBe(3)
  expect(info.leftOut).toEqual([])
})

test('a received share lists what it carries', () => {
  expect(carriedBy({ notes: '', settings: 0, choices: 0 })).toEqual([])
  expect(carriedBy({ notes: 'Use the farm map', settings: 3, choices: 2 })).toEqual([
    'notes',
    'configFiles',
    'problemChoices',
  ])
})

test('a mod that travelled as a Patreon post needs a file from the post', async () => {
  const { needsPatreonFile } = await import('./logic.ts')
  expect(needsPatreonFile({ site: 'patreon', reason: 'patreon' })).toBe(true)
  expect(needsPatreonFile({ site: 'patreon' })).toBe(false)
  expect(needsPatreonFile({ site: 'nexus', reason: 'no-file' })).toBe(false)
})

test('a mod that travelled as an itch.io page or needs a CurseForge key says what the receiver does', async () => {
  const { needsCurseForgeKey, needsItchFile } = await import('./logic.ts')
  expect(needsItchFile({ site: 'itch', reason: 'itch' })).toBe(true)
  expect(needsItchFile({ site: 'patreon', reason: 'patreon' })).toBe(false)
  expect(needsCurseForgeKey({ site: 'curseforge', reason: 'curseforge-key' })).toBe(true)
  expect(needsCurseForgeKey({ site: 'curseforge' })).toBe(false)
})

import { expect, test } from 'bun:test'
import type {
  Copy,
  Result,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/problems/models.ts'
import {
  type Drift,
  DriftKind,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/models.ts'
import type { Request } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/queue/models.ts'
import { testProfile } from '../profiles/testProfile.ts'
import {
  entryHasDrift,
  installableUpdate,
  installableUpdateOf,
  kindLabel,
  listedAgainstNexus,
  missingCount,
  modId,
  modStatusProblem,
  nexusKeepKey,
  offersUpdate,
  parseModId,
  preselect,
  problemCount,
  reshow,
  updateCount,
  updateFor,
  updatesForReview,
} from './lookup.ts'

const copy = (key: string, newest: boolean, nexus = false): Copy => ({
  key,
  name: 'S',
  version: '1',
  source: 'local',
  nexus,
  newest,
  needed: [],
  tooOld: [],
})

const want = { kind: 'update' } as Request

test('preselect keeps the newest copy', () => {
  expect(preselect([copy('old', false), copy('new', true)])).toBe('new')
})

test('preselect prefers the Nexus copy among equals', () => {
  expect(preselect([copy('a', true), copy('b', true, true)])).toBe('b')
})

test('Keep the Nexus copy is the recommended key when exactly one copy is from Nexus', () => {
  expect(nexusKeepKey([copy('a', false), copy('b', true, true)])).toBe('b')
  expect(nexusKeepKey([copy('a', true, true), copy('b', true, true)])).toBeNull()
})

test('a newer archive beats an older Nexus copy', () => {
  expect(preselect([copy('nexus', false, true), copy('archive', true)])).toBe('archive')
})

test('preselect falls back to Nexus, then the first, when versions are unknown', () => {
  expect(preselect([copy('a', false), copy('b', false, true)])).toBe('b')
  expect(preselect([copy('a', false), copy('b', false)])).toBe('a')
  expect(preselect([])).toBe('')
})

test("drift on an entry flags that entry's mods for status grouping", () => {
  const mod = { key: 'k', id: 'me.a', name: 'A', enabled: true }
  const drift: Drift = { kind: DriftKind.DriftChanged, folder: 'k', key: 'k' }
  const result = {
    missing: [],
    duplicates: [],
    broken: [],
    assetConflicts: [],
    settings: [],
    runErrors: [],
    drift: [drift],
    dismissed: [],
    held: [],
    unknown: false,
  }
  expect(
    modStatusProblem(
      result,
      mod as import('../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/models.ts').Mod,
    ),
  ).toBe(true)
  expect(entryHasDrift(result, 'k')).toBe(true)
  expect(
    entryHasDrift(
      { ...result, drift: [{ ...drift, kind: DriftKind.DriftUnknown, key: 'loose' }] },
      'k',
    ),
  ).toBe(false)
})

test('problems and updates are counted per finding', () => {
  expect(problemCount(null)).toBe(0)
  expect(
    problemCount({
      missing: [],
      duplicates: [{ id: 'me.a', name: 'A', copies: [] }],
      broken: [{ key: 'k', id: 'me.b', name: 'B', status: 'broken', brokeIn: '' }],
      assetConflicts: [],
      settings: [],
      runErrors: [
        {
          key: 'k2',
          id: 'me.c',
          name: 'C',
          count: 1,
          first: 'err',
          // A run that crashed: its errors count, where a run that went on is listed only.
          severe: true,
          runId: 'run-1',
        },
      ],
      drift: [{ kind: DriftKind.DriftChanged, folder: 'k', key: 'k' }],
      dismissed: [],
      unknown: false,
    }),
  ).toBe(3)
  expect(updateCount(null)).toBe(0)
})

test('missingCount is the missing dependencies and is excluded from badge problems', () => {
  const onlyMissing = {
    missing: [
      {
        dependentId: 'd',
        dependentName: 'Dep',
        id: 'a',
        minimumVersion: '',
        installedVersion: '',
        reason: 'absent',
        listed: false,
        note: '',
        optional: false,
        where: null,
      },
    ],
    duplicates: [],
    broken: [],
    assetConflicts: [],
    settings: [],
    runErrors: [],
    drift: [],
    dismissed: [],
    held: [],
    unknown: false,
  }
  expect(missingCount(null)).toBe(0)
  expect(missingCount(onlyMissing)).toBe(1)
  expect(problemCount(onlyMissing) - missingCount(onlyMissing)).toBe(0)
  expect(problemCount(onlyMissing)).toBe(1)
})

test('an update belongs to one copy of a mod', () => {
  const update = {
    key: 'a-1',
    id: 'Me.A',
    name: 'A',
    installed: '1',
    version: '2',
    url: '',
    nexusId: 0,
    githubRepo: '',
    source: '',
    unofficial: false,
    want,
  }
  const result = { updates: [update], held: [], unknown: false }
  expect(updateCount(result)).toBe(1)
  expect(updateFor(result, { key: 'a-1', id: 'me.a' })).toBe(update)
  expect(updateFor(result, { key: 'a-2', id: 'me.a' })).toBeUndefined()
})

test('a pin or skipped version hides that update', () => {
  expect(offersUpdate(undefined, '2.0.0')).toBe(true)
  expect(offersUpdate({ pinned: true }, '2.0.0')).toBe(false)
  expect(offersUpdate({ skipVersion: '2.0.0' }, '2.0.0')).toBe(false)
  expect(offersUpdate({ skipVersion: '2.0.0' }, '2.1.0')).toBe(true)
  expect(offersUpdate({ skipSources: ['GitHub'] }, '2.0.0', 'GitHub')).toBe(false)
  expect(offersUpdate({ skipSources: ['GitHub'] }, '2.0.0', 'Nexus')).toBe(true)
  const update = {
    key: 'a-1',
    id: 'me.a',
    name: 'A',
    installed: '1',
    version: '2.0.0',
    url: '',
    nexusId: 0,
    githubRepo: '',
    source: '',
    unofficial: false,
    want,
  }
  const result = { updates: [update], held: [], unknown: false }
  const pinned = testProfile({
    id: 'p',
    name: 'P',
    entries: [
      {
        key: 'a-1',
        previousKey: '',
        source: { kind: 'nexus', name: '' },
        mods: [],
        disabled: [],
        pinned: true,
      },
    ],
  })
  expect(updateCount(result, pinned)).toBe(0)
  expect(updateFor(result, { key: 'a-1', id: 'me.a' }, pinned)).toBeUndefined()
})

test('reshow keeps the loaded extras when the open mod is shown again', () => {
  const extras = { id: 'a/b' }
  const open = { detailId: 'a/b', extras }
  expect(reshow(open, { key: 'a', id: 'b' })).toEqual(open)
  expect(reshow(open, { key: 'a', id: 'c' })).toEqual({ detailId: 'a/c', extras: null })
  expect(reshow(open, null)).toEqual({ detailId: '', extras: null })
})

test('a removed Nexus page and unofficial versions are not installed by Update all', () => {
  const row = {
    key: 'k',
    id: 'me.a',
    name: 'A',
    installed: '1',
    version: '2',
    url: '',
    nexusId: 1,
    githubRepo: '',
    source: '',
    unofficial: false,
    want,
  }
  expect(listedAgainstNexus(row, { status: 'published', available: true })).toBe(true)
  expect(listedAgainstNexus(row, { status: 'deleted', available: true })).toBe(false)
  expect(installableUpdate({ ...row, unofficial: true, githubRepo: 'a/b', nexusId: 0 })).toBe(false)
  expect(installableUpdate({ ...row, unofficial: false, githubRepo: 'a/b', nexusId: 0 })).toBe(true)
})

test('Update in all profiles skips an update the queue cannot download', () => {
  const row = {
    key: 'k',
    id: 'me.a',
    name: 'A',
    installed: '1',
    version: '2',
    url: 'https://x',
    nexusId: 0,
    githubRepo: '',
    source: '',
    unofficial: false,
    want,
  }
  const ok = { ...row, nexusId: 7 }
  expect(installableUpdateOf([row, ok], 'me.a')).toBe(ok)
  expect(installableUpdateOf([row, { ...ok, pickFile: true }], 'me.a')).toBeUndefined()
})

test('review updates use the same Nexus-filtered list as the count', () => {
  const result = {
    updates: [
      {
        key: 'a',
        id: 'a',
        name: 'A',
        installed: '1',
        version: '2',
        url: '',
        nexusId: 1,
        githubRepo: '',
        source: '',
        unofficial: false,
        want,
      },
      {
        key: 'b',
        id: 'b',
        name: 'B',
        installed: '1',
        version: '2',
        url: '',
        nexusId: 2,
        githubRepo: '',
        source: '',
        unofficial: false,
        want,
      },
    ],
    held: [],
    unknown: false,
  }
  const details = {
    1: { details: { page: { status: 'published', available: true } } },
    2: { details: { page: { status: 'deleted', available: true } } },
  }
  expect(updatesForReview(result, undefined, details).map((u) => u.key)).toEqual(['a'])
  expect(updateCount(result, undefined, details)).toBe(1)
})

test('optional and outside requirements are not counted as missing or as problems', () => {
  const row = {
    dependentId: 'd',
    dependentName: 'Dep',
    id: 'a',
    minimumVersion: '',
    installedVersion: '',
    reason: 'absent',
    listed: true,
    note: '',
    optional: true,
    external: false,
    where: null,
  }
  const result = {
    missing: [row, { ...row, optional: false, external: true }],
    duplicates: [],
    broken: [],
    assetConflicts: [],
    settings: [],
    runErrors: [],
    drift: [],
    dismissed: [],
    held: [],
    unknown: false,
  }
  expect(missingCount(result)).toBe(0)
  expect(problemCount(result)).toBe(0)
  // Cleanup is low priority, set apart on the Problems tab like cosmetic conflicts, and never counted.
  expect(problemCount({ ...result, cleanup: [{} as NonNullable<Result['cleanup']>[number]] })).toBe(
    0,
  )
})

test('a file conflict increments the problem count', () => {
  const result: Result = {
    missing: [],
    duplicates: [],
    broken: [],
    assetConflicts: [],
    settings: [],
    runErrors: [],
    drift: [],
    dismissed: [],
    unknown: false,
  }
  expect(problemCount(result)).toBe(0)
  expect(
    problemCount(result, [{ winner: 'keep', beaten: ['lose'], paths: ['BepInEx/plugins/x.dll'] }]),
  ).toBe(1)
})

test('a direct source shows its brand name, not its id', () => {
  const labels = {
    archive: 'Archive',
    nexus: 'Nexus Mods',
    github: 'GitHub',
    thunderstore: 'Thunderstore',
  }
  expect(kindLabel('curseforge', labels)).toBe('CurseForge')
  expect(kindLabel('nexus', labels)).toBe('Nexus Mods')
})

test('parseModId reads modId back', () => {
  expect(parseModId(modId({ key: 'nexus-1-2', id: 'Me.Mod' }))).toEqual({
    key: 'nexus-1-2',
    id: 'Me.Mod',
  })
  expect(parseModId('no-separator')).toBeNull()
})

test('the review teaser names the first offered update, not a withheld one before it', () => {
  const row = (key: string, nexusId: number) => ({
    key,
    id: key,
    name: key,
    installed: '1',
    version: '2',
    url: '',
    nexusId,
    githubRepo: '',
    source: '',
    unofficial: false,
    want,
  })
  const result = { updates: [row('hidden', 7), row('offered', 0)], held: [], unknown: false }
  const details = { 7: { details: { page: { status: 'published', available: false } } } }
  const [first] = updatesForReview(result, undefined, details)
  expect(first?.name).toBe('offered')
})

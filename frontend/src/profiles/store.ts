import { msg } from '@lingui/core/macro'
import { keepFields, sameValue } from '@rethunk/react-load-hooks'
import { Events } from '@wailsio/runtime'
import { create } from 'zustand'
import type { GameInfo } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/game/models.ts'
import type {
  Profile,
  TrashItem,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/models.ts'
import {
  Create,
  CreateIn,
  Delete,
  Duplicate,
  ListDamaged,
  ListTrash,
  MakeServer,
  OpenFolder,
  Purge,
  PurgeTrash,
  Rename,
  Reorder,
  Repair,
  Restore,
  SetAppearance,
  UndoRepair,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/service.ts'
import { SetLastProfile } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/settings/service.ts'
import { loadGameStatus } from '../games/status.ts'
import { i18n } from '../i18n/index.ts'
import { useSettings } from '../settings/store.ts'
import { reportError } from '../toasts/report.ts'
import { setLatestChange, useToasts } from '../toasts/store.ts'
import { settledLastProfile } from './lastProfile.ts'
import { applyLaunchOptions, applyLaunchSettings, applyTestCopies } from './launchSetters.ts'
import { listProfiles } from './listProfiles.ts'

const fail = reportError

function splitListed(list: Profile[] | null | undefined) {
  const all = list ?? []
  return {
    profiles: all.filter((p) => !(p.error || p.missing)),
    damaged: all.filter((p) => Boolean(p.error) || p.missing),
  }
}

const listedId = (profiles: Profile[], id: string | undefined) =>
  profiles.find((p) => p.id === id)?.id ?? ''

const firstListed = (profiles: Profile[]) => profiles[0]?.id ?? ''

function ensureListed(
  get: () => { profiles: Profile[]; openId: string; open: (id: string) => void },
) {
  const { profiles, openId } = get()
  if (!profiles.some((p) => p.id === openId)) {
    get().open(firstListed(profiles))
  }
}

// How a copy of a profile is made, and what is said when it fails.
interface ProfileCopy {
  copy: (game: string, id: string) => Promise<Profile>
  failure: () => string
}
const DUPLICATE: ProfileCopy = {
  copy: Duplicate,
  failure: () => i18n._(msg`Could not duplicate the profile`),
}
const MAKE_SERVER: ProfileCopy = {
  copy: MakeServer,
  failure: () => i18n._(msg`Could not make a server profile`),
}

async function duplicateProfile(
  get: () => { game: GameInfo | null; open: (id: string) => void },
  set: (p: { profiles: Profile[] }) => void,
  id: string,
  how: ProfileCopy = DUPLICATE,
) {
  const { game } = get()
  if (!game) {
    return
  }
  try {
    const p = await how.copy(game.id, id)
    const listed = splitListed((await listProfiles(game.id)) ?? [p])
    if (get().game?.id !== game.id) {
      return
    }
    set({ ...listed })
    get().open(p.id)
  } catch (e) {
    fail(how.failure())(e)
  }
}

const withoutChange = (p: Profile) => ({ ...p, lastChange: '' })

function keepSaved(prev: Profile[], next: Profile[]): Profile[] {
  const kept = next.map((p) => {
    const was = prev.find((x) => x.id === p.id)
    if (!was) {
      return p
    }
    return sameValue(withoutChange(was), withoutChange(p)) ? was : keepFields(was, p)
  })
  return sameValue(prev, kept) ? prev : kept
}

async function refreshList(
  get: () => { game: GameInfo | null; profiles: Profile[]; damaged: Profile[] },
  set: (p: { profiles: Profile[]; damaged: Profile[] }) => void,
) {
  const { game } = get()
  if (game) {
    const listed = splitListed((await listProfiles(game.id)) ?? [])
    // A reply for the game left meanwhile must not land in the next game's list.
    if (get().game?.id === game.id) {
      // Every save is followed by this reread; profiles it did not change keep their objects, so the screens showing
      // them do not redraw a second time. The reread leaves out lastChange, which only a save returns.
      set({
        profiles: keepSaved(get().profiles, listed.profiles),
        damaged: keepSaved(get().damaged, listed.damaged),
      })
    }
  }
}

async function purgeProfile(
  get: () => { game: GameInfo | null; loadTrash: () => Promise<void> },
  id: string,
) {
  const { game } = get()
  if (!game) {
    return
  }
  await Purge(game.id, id)
  await get().loadTrash()
}

async function purgeAllTrash(get: () => { game: GameInfo | null; loadTrash: () => Promise<void> }) {
  const { game } = get()
  if (!game) {
    return
  }
  await PurgeTrash(game.id)
  await get().loadTrash()
}

async function deleteProfile(
  get: () => {
    game: GameInfo | null
    profiles: Profile[]
    ensureOpen: () => void
    loadTrash: () => Promise<void>
    restore: (id: string) => Promise<void>
  },
  set: (
    fn: (s: { profiles: Profile[]; damaged: Profile[] }) => {
      profiles: Profile[]
      damaged: Profile[]
    },
  ) => void,
  id: string,
) {
  const { game } = get()
  if (!game) {
    return
  }
  const gone = get().profiles.find((p) => p.id === id)
  await Delete(game.id, id)
  set((s) => ({
    profiles: s.profiles.filter((x) => x.id !== id),
    damaged: s.damaged.filter((x) => x.id !== id),
  }))
  get().ensureOpen()
  useToasts.getState().push({
    kind: 'success',
    title: gone ? i18n._(msg`Deleted ${{ name: gone.name }}`) : i18n._(msg`Deleted profile`),
    action: {
      label: i18n._(msg`Undo`),
      profileId: id,
      run: () => get().restore(id),
    },
  })
}

async function reorderProfiles(
  get: () => { game: GameInfo | null; profiles: Profile[] },
  set: (p: { profiles: Profile[] }) => void,
  ids: string[],
) {
  const { game, profiles } = get()
  if (!game) {
    return
  }
  const byId = new Map(profiles.map((p) => [p.id, p]))
  set({ profiles: ids.flatMap((id) => byId.get(id) ?? []) })
  try {
    await Reorder(game.id, ids)
  } catch (e) {
    fail(i18n._(msg`Could not save the profile order`))(e)
    set({ profiles })
  }
}

async function repairProfile(
  get: () => {
    game: GameInfo | null
    refresh: () => Promise<void>
  },
  id: string,
) {
  const { game } = get()
  if (!game) {
    return
  }
  const repaired = await Repair(game.id, id)
  await get().refresh()
  useToasts.getState().push({
    kind: 'success',
    title: i18n._(msg`Repaired ${{ name: repaired.name || id }}`),
    action: {
      label: i18n._(msg`Undo`),
      profileId: id,
      run: async () => {
        await UndoRepair(game.id, id)
        await get().refresh()
      },
    },
  })
}

async function restoreProfile(
  get: () => {
    game: GameInfo | null
    profiles: Profile[]
    ensureOpen: () => void
    loadTrash: () => Promise<void>
  },
  set: (patch: { profiles: Profile[]; damaged?: Profile[] }) => void,
  id: string,
) {
  const { game } = get()
  if (!game) {
    return
  }
  await Restore(game.id, id)
  const listed = splitListed((await listProfiles(game.id)) ?? [])
  if (get().game?.id !== game.id) {
    return
  }
  set(listed)
  get().ensureOpen()
  await get().loadTrash()
}

async function read(gameId: string, current: string) {
  const [{ games }, list, damagedList] = await Promise.all([
    loadGameStatus(),
    listProfiles(gameId),
    ListDamaged(gameId),
  ])
  const { profiles } = splitListed(list)
  const damaged = damagedList ?? splitListed(list).damaged
  const last = useSettings.getState().lastProfile?.[gameId]
  const openId = listedId(profiles, current) || settledLastProfile(profiles, last)
  // A remembered profile deleted elsewhere is replaced, so nothing else keeps asking for it.
  if (last && !listedId(profiles, last) && !damaged.some((p) => p.id === last)) {
    useSettings.setState((s) => ({ lastProfile: { ...s.lastProfile, [gameId]: openId } }))
    SetLastProfile(gameId, openId).catch(fail(i18n._(msg`Could not save the open profile`)))
  }
  return { game: games.find((g) => g.id === gameId) ?? null, profiles, damaged, openId }
}

// loads counts load calls, so a reply from an earlier one is dropped.
let loads = 0

export const useProfiles = create<{
  game: GameInfo | null
  profiles: Profile[]
  damaged: Profile[]
  trash: TrashItem[]
  openId: string
  loaded: boolean
  // The game whose last load failed, for Retry; empty when nothing failed.
  failed: string
  // prefer opens that profile once read, unless another is opened meanwhile.
  load: (gameId: string, prefer?: string) => Promise<void>
  open: (id: string) => void
  create: (name: string, folder?: string) => Promise<void>
  // Rejects with the reason when the name is refused, for the field to show.
  rename: (id: string, name: string) => Promise<boolean>
  setAppearance: (id: string, color: string, icon: string) => Promise<void>
  setLaunchOptions: (id: string, options: string) => Promise<void>
  // How many copies the Develop tab's Test starts for the profile; 0 lets the tab choose.
  setTestCopies: (id: string, n: number) => Promise<void>
  setLaunchSettings: (id: string, prefix: string, env: string) => Promise<void>
  replace: (profile: Profile) => void
  refresh: () => Promise<void>
  loadTrash: () => Promise<void>
  duplicate: (id: string) => Promise<void>
  makeServer: (id: string) => Promise<void>
  openFolder: (id: string) => Promise<void>
  repair: (id: string) => Promise<void>
  remove: (id: string) => Promise<void>
  restore: (id: string) => Promise<void>
  purge: (id: string) => Promise<void>
  purgeTrash: () => Promise<void>
  reorder: (ids: string[]) => Promise<void>
  ensureOpen: () => void
}>((set, get) => ({
  game: null,
  profiles: [],
  damaged: [],
  trash: [],
  openId: '',
  loaded: false,
  failed: '',
  load: async (gameId, prefer) => {
    // Coming back to the same game refreshes behind the screen instead of blanking it.
    const same = get().loaded && get().game?.id === gameId
    if (!same) {
      set({ loaded: false, failed: '' })
    }
    const before = get().openId
    loads += 1
    const seq = loads
    try {
      const next = await read(gameId, prefer ?? (same ? before : ''))
      // Switching games quickly starts a newer load; its reply wins whichever arrives first.
      if (seq !== loads) {
        return
      }
      // A profile opened while the read was in flight wins over what the read resolved.
      const now = get().openId
      const openId = now !== before && listedId(next.profiles, now) ? now : next.openId
      set({ ...next, openId, loaded: true, failed: '' })
    } catch (e) {
      if (seq !== loads) {
        return
      }
      if (!same) {
        set({ failed: gameId })
      }
      fail(i18n._(msg`Could not read profiles`))(e)
    }
  },
  open: (id) => {
    const { game } = get()
    set({ openId: id })
    if (game) {
      // A reload that falls back to the remembered profile reads this copy, so it must not wait for the backend.
      useSettings.setState((s) => ({ lastProfile: { ...s.lastProfile, [game.id]: id } }))
      SetLastProfile(game.id, id).catch(fail(i18n._(msg`Could not save the open profile`)))
    }
  },
  create: async (name, folder) => {
    const { game } = get()
    if (!game) {
      throw new Error('no game open')
    }
    const p = folder ? await CreateIn(game.id, name, folder) : await Create(game.id, name)
    set((s) => ({ profiles: [...s.profiles, p] }))
    get().open(p.id)
  },
  rename: async (id, name) => {
    const { game } = get()
    if (!game) {
      return false
    }
    const p = await Rename(game.id, id, name)
    set((s) => ({ profiles: s.profiles.map((x) => (x.id === id ? p : x)) }))
    return true
  },
  setAppearance: async (id, color, icon) => {
    const { game } = get()
    if (game) {
      get().replace(await SetAppearance(game.id, id, color, icon))
    }
  },
  setLaunchOptions: (id, options) => applyLaunchOptions(get, id, options),
  setTestCopies: (id, n) => applyTestCopies(get, id, n),
  setLaunchSettings: (id, prefix, env) => applyLaunchSettings(get, id, prefix, env),
  replace: (p) =>
    set((s) => {
      const at = s.profiles.findIndex((x) => x.id === p.id)
      return at < 0 || sameValue(s.profiles[at], p)
        ? s
        : { profiles: s.profiles.map((x, i) => (i === at ? keepFields(x, p) : x)) }
    }),
  refresh: () => refreshList(get, set),
  loadTrash: async () => {
    const { game } = get()
    if (game) {
      try {
        const trash = (await ListTrash(game.id)) ?? []
        if (get().game?.id === game.id) {
          set({ trash })
        }
      } catch (e) {
        fail(i18n._(msg`Could not read profiles`))(e)
      }
    }
  },
  duplicate: (id) => duplicateProfile(get, set, id),
  makeServer: (id) => duplicateProfile(get, set, id, MAKE_SERVER),
  openFolder: async (id) => {
    const { game } = get()
    if (!game) {
      return
    }
    try {
      await OpenFolder(game.id, id)
    } catch (e) {
      fail(i18n._(msg`Could not open the folder`))(e)
    }
  },
  repair: async (id) => {
    try {
      await repairProfile(get, id)
    } catch (e) {
      fail(i18n._(msg`Could not repair profile`))(e)
    }
  },
  remove: async (id) => {
    try {
      await deleteProfile(get, set, id)
    } catch (e) {
      fail(i18n._(msg`Could not delete the profile`))(e)
    }
    await get().loadTrash()
  },
  restore: async (id) => {
    try {
      await restoreProfile(get, set, id)
    } catch (e) {
      fail(i18n._(msg`Could not restore the profile`))(e)
    }
  },
  purge: async (id) => {
    try {
      await purgeProfile(get, id)
    } catch (e) {
      fail(i18n._(msg`Could not permanently delete the profile`))(e)
    }
  },
  purgeTrash: async () => {
    try {
      await purgeAllTrash(get)
    } catch (e) {
      fail(i18n._(msg`Could not empty the trash`))(e)
    }
  },
  reorder: (ids) => reorderProfiles(get, set, ids),
  ensureOpen: () => ensureListed(get),
}))

// The command line changes profiles through the running app, which then names the game; reload it when it is open.
export function initProfilesChanged() {
  setLatestChange((id) => getProfile(id)?.lastChange ?? '')
  Events.On('profiles:changed', (event) => {
    const s = useProfiles.getState()
    if (s.game?.id === event.data) {
      s.refresh()
        .then(() => {
          s.ensureOpen()
          return s.loadTrash()
        })
        .catch(() => undefined)
    }
  })
}

export const openProfileOf = (s: { profiles: Profile[]; openId: string }) =>
  s.profiles.find((p) => p.id === s.openId)

export const profileById = (id: string | undefined) => (s: { profiles: Profile[] }) =>
  s.profiles.find((p) => p.id === id)

export const profileByIdIncludingDamaged =
  (id: string | undefined) => (s: { profiles: Profile[]; damaged: Profile[] }) =>
    profileById(id)(s) ?? s.damaged.find((p) => p.id === id)

export const getProfile = (id: string | undefined) => profileById(id)(useProfiles.getState())

// useProfileLoader is the loader of the profile with this id (the open one by default), whose flags say which tabs
// and tools apply to it.
export function useProfileLoader(profileId?: string) {
  const game = useProfiles((s) => s.game)
  const loaderId =
    useProfiles((s) => s.profiles.find((p) => p.id === (profileId ?? s.openId))?.loader) ||
    game?.loaderId
  return game?.loaders?.find((l) => l.id === loaderId)
}

import { msg } from '@lingui/core/macro'
import {
  GraphicsAnswered,
  GraphicsAsk,
  StartPreset,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/launchsvc/service.ts'
import type { Broken } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/problems/models.ts'
import { UpdateWarning } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/problems/service.ts'
import { SetOverrides } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/service.ts'
import type { Fit } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/savessvc/models.ts'
import {
  Dismiss,
  LastSaveGap,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/savessvc/service.ts'
import { SetByKey } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/settings/service.ts'
import { type TabId, useTab } from '../game/tab.ts'
import { i18n } from '../i18n/index.ts'
import { isGameId, useNav } from '../nav/store.ts'
import { foldedOverrides, resolveOverride } from '../profiles/overrideValue.ts'
import { getProfile, useProfiles } from '../profiles/store.ts'
import { useSettings } from '../settings/store.ts'
import { reportError, reportUnexpected, toastError } from '../toasts/report.ts'
import {
  type AutoUpdateRestorePoint,
  type AutoUpdateResult,
  isAutoUpdateError,
  updateBeforePlay,
} from './autoUpdate.ts'
import { answerTargets } from './graphicsAsk.ts'
import { gatherPlayIssues, type PlayIssueGroup } from './playIssues.ts'

type UpdateContext = {
  restorePoint: AutoUpdateRestorePoint
  previousRunId: string
  previousErrors: number | null
}

type UpdateRollback = {
  context: UpdateContext
  game: string
  profile: string
}

type UpdateWarn = {
  game: string
  profile: string
  direct: boolean
  recorded: string
  installed: string
  broken: Broken[]
  update?: UpdateContext
}

type SaveWarn = {
  game: string
  profile: string
  direct: boolean
  save: Fit
  update?: UpdateContext
}

type PlayCheck = {
  game: string
  profile: string
  direct: boolean
  groups: PlayIssueGroup[]
  skipPlayCheck: boolean
}

type GraphicsPrompt = {
  game: string
  profile: string
  direct: boolean
  afterEarlyExit: boolean
}

type LaunchSet = (p: {
  graphicsAsk?: GraphicsPrompt | null
  starting?: boolean
  startingProfile?: string
  updating?: number
  updateWarn?: UpdateWarn | null
  saveWarn?: SaveWarn | null
  playCheck?: PlayCheck | null
  updateRollback?: UpdateRollback | null
}) => void

type LaunchGet = () => {
  starting: boolean
  playCheck: PlayCheck | null
  updateWarn: UpdateWarn | null
  saveWarn: SaveWarn | null
  graphicsAsk: GraphicsPrompt | null
}

function updateContext(result: AutoUpdateResult): UpdateContext | undefined {
  return result.restorePoint ? { ...result, restorePoint: result.restorePoint } : undefined
}

function updateFailure(error: unknown, resume: () => Promise<void>) {
  const point = isAutoUpdateError(error) ? error.restorePoint : undefined
  toastError(i18n._(msg`Could not update mods before Play`), error, {
    ...(point && point.updates.length > 0
      ? { detail: i18n._(msg`Roll back the completed updates from the profile history.`) }
      : {}),
    action: { label: i18n._(msg`Play anyway`), run: resume },
  })
}

// The preset one Play was started with, kept until that launch ends so the warning dialogs a launch can pass through
// resume with it.
let pendingPreset = ''

function setPendingPreset(name: string) {
  pendingPreset = name
}

async function startProfile(opts: {
  set: LaunchSet
  game: string
  profile: string
  direct: boolean
  update: UpdateContext | undefined
}) {
  if (opts.update) {
    opts.set({
      updateRollback: { context: opts.update, game: opts.game, profile: opts.profile },
    })
  }
  try {
    await StartPreset(opts.game, opts.profile, '', pendingPreset, opts.direct)
  } catch (error) {
    pendingPreset = ''
    opts.set({ starting: false, startingProfile: '', updateRollback: null })
    toastError(i18n._(msg`Could not launch the game`), error, { log: 'game' })
  }
}

// True when Play must stop: the dialog is up, or the check failed and said so.
async function graphicsPending(opts: {
  set: LaunchSet
  game: string
  profile: string
  direct: boolean
}): Promise<boolean> {
  opts.set({ starting: true, startingProfile: opts.profile })
  try {
    const ask = await GraphicsAsk(opts.game, opts.profile)
    if (!ask.ask) {
      return false
    }
    opts.set({
      starting: false,
      startingProfile: '',
      graphicsAsk: {
        game: opts.game,
        profile: opts.profile,
        direct: opts.direct,
        afterEarlyExit: ask.afterEarlyExit,
      },
    })
  } catch (e) {
    opts.set({ starting: false, startingProfile: '' })
    reportError(i18n._(msg`Could not check the graphics setting`))(e)
  }
  return true
}

async function startWithWarning(opts: {
  get: LaunchGet
  set: LaunchSet
  game: string
  profile: string
  direct: boolean
  skipPrePlay?: boolean
  forceUpdate?: boolean
  // The player just accepted the newest save's missing mods, so they are not looked up again.
  saveAccepted?: boolean
}) {
  if (opts.get().starting) {
    return
  }
  if (await graphicsPending(opts)) {
    return
  }
  if (!opts.skipPrePlay) {
    const listed = getProfile(opts.profile)
    const skipCheck =
      resolveOverride(
        'skipPlayCheck',
        String(useSettings.getState().games?.[opts.game]?.skipPlayCheck ?? false),
        listed ? foldedOverrides(listed) : undefined,
      ) === 'true'
    if (!skipCheck) {
      opts.set({ starting: true, startingProfile: opts.profile })
      try {
        const groups = await gatherPlayIssues(opts.game, opts.profile)
        if (groups.length > 0) {
          opts.set({
            starting: false,
            startingProfile: '',
            playCheck: {
              game: opts.game,
              profile: opts.profile,
              direct: opts.direct,
              groups,
              skipPlayCheck: skipCheck,
            },
          })
          return
        }
      } catch (e) {
        opts.set({ starting: false, startingProfile: '' })
        reportError(i18n._(msg`Could not check profile`))(e)
        return
      }
    }
  }
  opts.set({ starting: true, startingProfile: opts.profile })
  let update: UpdateContext | undefined
  try {
    update = updateContext(
      await updateBeforePlay(
        opts.game,
        opts.profile,
        (count) => opts.set({ updating: count }),
        opts.forceUpdate === true,
      ),
    )
  } catch (error) {
    opts.set({ starting: false, startingProfile: '', updating: 0 })
    updateFailure(error, async () => {
      opts.set({ starting: true, startingProfile: opts.profile })
      await startProfile({
        set: opts.set,
        game: opts.game,
        profile: opts.profile,
        direct: opts.direct,
        update: undefined,
      })
    })
    return
  }
  opts.set({ updating: 0 })
  try {
    const warning = await UpdateWarning(opts.game, opts.profile)
    if (warning.changed) {
      opts.set({
        starting: false,
        startingProfile: '',
        updateWarn: {
          game: opts.game,
          profile: opts.profile,
          direct: opts.direct,
          recorded: warning.recorded,
          installed: warning.installed,
          broken: warning.broken ?? [],
          ...(update ? { update } : {}),
        },
      })
      return
    }
  } catch (e) {
    opts.set({ starting: false, startingProfile: '' })
    reportError(i18n._(msg`Could not check the game version`))(e)
    return
  }
  await saveCheckThenStart({ ...opts, update })
}

async function saveCheckThenStart(opts: {
  set: LaunchSet
  game: string
  profile: string
  direct: boolean
  update: UpdateContext | undefined
  saveAccepted?: boolean
}) {
  const update = opts.update
  try {
    const [save, gap] = opts.saveAccepted
      ? [null, false]
      : await LastSaveGap(opts.game, opts.profile)
    if (gap && save) {
      opts.set({
        starting: false,
        startingProfile: '',
        saveWarn: {
          game: opts.game,
          profile: opts.profile,
          direct: opts.direct,
          save,
          ...(update ? { update } : {}),
        },
      })
      return
    }
  } catch {
    // Save check unavailable; continue launching.
  }
  await startProfile({
    set: opts.set,
    game: opts.game,
    profile: opts.profile,
    direct: opts.direct,
    update,
  })
}

async function answerGraphics(get: LaunchGet, set: LaunchSet, choice: string) {
  const ask = get().graphicsAsk
  set({ graphicsAsk: null })
  if (!ask) {
    return
  }
  try {
    await SetByKey('graphicsApi', choice, ask.game)
    await GraphicsAnswered(ask.game, ask.profile, choice)
    const listed = getProfile(ask.profile)
    const overrides = listed ? foldedOverrides(listed) : undefined
    if (answerTargets(overrides).profileOverride) {
      useProfiles
        .getState()
        .replace(await SetOverrides(ask.game, ask.profile, { ...overrides, graphicsApi: choice }))
    }
  } catch (e) {
    reportError(i18n._(msg`Could not save the graphics choice`))(e)
    return
  }
  await startWithWarning({ get, set, game: ask.game, profile: ask.profile, direct: ask.direct })
}

// Playing anyway accepts the save's missing mods, so the same list does not stop the next launch.
async function acceptSaveGap(folder: string, ids: string[]) {
  await Promise.all(ids.map((id) => Dismiss(folder, id)))
}

async function playAnyway(get: LaunchGet, set: LaunchSet) {
  const check = get().playCheck
  if (check) {
    set({ playCheck: null })
    const gaps = check.groups.filter((g) => g.saveMissing?.length)
    const accepted =
      gaps.length > 0 &&
      (await Promise.all(
        gaps.map((g) => acceptSaveGap(g.saveFolder ?? '', g.saveMissing ?? [])),
      ).then(
        () => true,
        (e) => {
          reportUnexpected(e)
          return false
        },
      ))
    await startWithWarning({
      get,
      set,
      game: check.game,
      profile: check.profile,
      direct: check.direct,
      skipPrePlay: true,
      saveAccepted: accepted,
    })
    return
  }
  const updateWarn = get().updateWarn
  if (updateWarn) {
    set({ updateWarn: null, starting: true, startingProfile: updateWarn.profile })
    await saveCheckThenStart({
      set,
      game: updateWarn.game,
      profile: updateWarn.profile,
      direct: updateWarn.direct,
      update: updateWarn.update,
    })
    return
  }
  const warn = get().saveWarn
  set({ saveWarn: null })
  if (!warn) {
    return
  }
  await acceptSaveGap(
    warn.save.folder,
    (warn.save.missing ?? []).map((m) => m.id),
  ).catch(reportUnexpected)
  set({ starting: true, startingProfile: warn.profile })
  await startProfile({
    set,
    game: warn.game,
    profile: warn.profile,
    direct: warn.direct,
    update: warn.update,
  })
}

async function updateAndPlay(get: LaunchGet, set: LaunchSet) {
  const check = get().playCheck
  set({ playCheck: null })
  if (!check) {
    return
  }
  await startWithWarning({
    get,
    set,
    game: check.game,
    profile: check.profile,
    direct: check.direct,
    skipPrePlay: true,
    forceUpdate: true,
  })
}

// Opens the tab a launch warning points at, on the warning's game and profile.
function openWarnTab(warn: { game: string; profile: string } | null, tab: TabId) {
  if (!warn) {
    return
  }
  if (isGameId(warn.game)) {
    useNav.getState().openGame(warn.game)
  }
  useProfiles.getState().open(warn.profile)
  useTab.getState().setTab(tab)
}

function openProblems(get: LaunchGet, set: LaunchSet) {
  const { playCheck, updateWarn } = get()
  set(playCheck ? { playCheck: null } : { updateWarn: null })
  openWarnTab(playCheck ?? updateWarn, 'problems')
}

export type { GraphicsPrompt, PlayCheck, SaveWarn, UpdateContext, UpdateRollback, UpdateWarn }
export {
  answerGraphics,
  openProblems,
  openWarnTab,
  playAnyway,
  setPendingPreset,
  startProfile,
  startWithWarning,
  updateAndPlay,
}

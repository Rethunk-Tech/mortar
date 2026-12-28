import { msg } from '@lingui/core/macro'
import type {
  HistoryEvent,
  Profile,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/models.ts'
import {
  History,
  Revert,
  Snapshot,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/service.ts'
import { i18n } from '../i18n/index.ts'
import { listNames } from '../i18n/list.ts'
import { download } from '../queue/actions.ts'
import { errorDetails } from '../toasts/errorKind.ts'
import { changeStillLatest } from '../toasts/history.ts'
import { type InlineError, inlineError, logAction } from '../toasts/report.ts'
import { useToasts } from '../toasts/store.ts'
import {
  downloadWantsForEntries,
  entriesMatchingMissing,
  missingModNames,
  parseMissingStoreList,
  type RevertWant,
  type UndoEntry,
  undoRevertTarget,
  unfetchableNames,
} from '../toasts/undo.ts'
import { getProfile, useProfiles } from './store.ts'

type RevertOutcome = {
  events: HistoryEvent[]
  error: InlineError | null
  missingEvent: string
  missingNames: string[]
  missingWants: RevertWant[]
  // Missing mods with no source to download them from again.
  missingUnfetchable: string[]
  // The revert failed on missing mods, but the change's record could not be read to name them.
  missingUnread: boolean
}

const emptyMissing = {
  missingEvent: '',
  missingNames: [] as string[],
  missingWants: [] as RevertWant[],
  missingUnfetchable: [] as string[],
  missingUnread: false,
}

/** Says in a toast which mods a failed revert lacks, for a caller with no missing-mods UI of its own. */
function pushMissingToast(outcome: RevertOutcome) {
  if (outcome.missingUnread) {
    useToasts.getState().push({
      kind: 'error',
      title: i18n._(
        msg`Could not undo: some mods are missing, and the change's record could not be read.`,
      ),
      action: logAction(),
    })
    return
  }
  if (outcome.missingNames.length === 0) {
    return
  }
  const list = listNames(outcome.missingNames)
  const wants = outcome.missingWants
  useToasts.getState().push({
    kind: 'error',
    title: i18n._(msg`Could not undo. Missing from the store: ${list}`),
    ...(outcome.missingUnfetchable.length > 0
      ? {
          body: i18n._(
            msg`Mortar cannot download ${{ names: listNames(outcome.missingUnfetchable) }} again.`,
          ),
        }
      : {}),
    ...(wants.length > 0
      ? { action: { label: i18n._(msg`Download missing`), run: () => download(wants) } }
      : { action: logAction() }),
  })
}

async function missingFromError(
  game: string,
  profileId: string,
  eventId: string,
  e: unknown,
): Promise<Omit<RevertOutcome, 'events'>> {
  const message = inlineError(e)
  // The sentence names only the error's kind; the mods are listed in Go's own text.
  const listed = parseMissingStoreList(errorDetails(e))
  if (listed.length === 0) {
    return { error: message, ...emptyMissing }
  }
  try {
    const snap = ((await Snapshot(game, profileId, eventId)) ?? []) as UndoEntry[]
    const hit = entriesMatchingMissing(snap, listed)
    const names = missingModNames(hit)
    return {
      error: message,
      missingEvent: eventId,
      missingNames: names.length > 0 ? names : listed,
      missingWants: downloadWantsForEntries(hit),
      missingUnfetchable: unfetchableNames(hit),
      missingUnread: false,
    }
  } catch {
    return { error: message, ...emptyMissing, missingEvent: eventId, missingUnread: true }
  }
}

function pushRevertUndo(game: string, profileId: string, beforeId: string, next: Profile) {
  useToasts.getState().push({
    kind: 'success',
    title: i18n._(msg`Restored ${{ name: next.name }} to before that change`),
    action: {
      label: i18n._(msg`Undo`),
      profileId,
      run: async () => {
        useProfiles.getState().replace(await Revert(game, profileId, beforeId))
      },
      live: () => {
        const current = getProfile(profileId)
        if (!current) {
          return { disabled: true, reason: i18n._(msg`That profile is gone.`) }
        }
        for (const entry of next.entries ?? []) {
          const state = changeStillLatest(
            current,
            entry.key,
            (entry.mods ?? []).map((mod) => mod.id),
          )
          if (state.disabled) {
            return state
          }
        }
        return { disabled: false }
      },
    },
  })
}

export async function revertHistoryEvent(
  game: string,
  profileId: string,
  eventId: string,
  events: HistoryEvent[],
): Promise<RevertOutcome> {
  const beforeId = undoRevertTarget(events)
  try {
    const next = await Revert(game, profileId, eventId)
    useProfiles.getState().replace(next)
    if (beforeId !== '') {
      pushRevertUndo(game, profileId, beforeId, next)
    }
    return { events: (await History(game, profileId)) ?? [], error: null, ...emptyMissing }
  } catch (e) {
    return {
      events,
      ...(await missingFromError(game, profileId, eventId, e)),
    }
  }
}

export { pushMissingToast }

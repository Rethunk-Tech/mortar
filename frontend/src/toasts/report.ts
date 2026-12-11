import { msg } from '@lingui/core/macro'
import { OpenAppLog } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/settings/service.ts'
import { useTab } from '../game/tab.ts'
import { i18n } from '../i18n/index.ts'
import { sentence as capitalised } from '../i18n/sentence.ts'
import { openSettings, routeGame, useNav } from '../nav/store.ts'
import { errorDetails, errorKind as kindOf } from './errorKind.ts'

import { type ToastAction, useToasts } from './store.ts'

// Built on call, not at import: Lingui macros only run inside compiled code, and this module is
// imported nearly everywhere, tests included.
function sentence(kind: ReturnType<typeof kindOf>): string {
  switch (kind) {
    case 'not_found':
      return i18n._(msg`That item could not be found.`)
    case 'busy':
      return i18n._(msg`The game is already running.`)
    case 'locked':
      return i18n._(msg`Waiting for you to unlock the keyring.`)
    case 'network':
      return i18n._(msg`A network request failed.`)
    case 'permission':
      return i18n._(msg`Mortar does not have permission to do that.`)
    case 'disk_full':
      return i18n._(msg`The disk is full.`)
    case 'damaged':
      return i18n._(msg`That data could not be read.`)
    case 'invalid':
      return i18n._(msg`That request was not valid.`)
    case 'other_game':
      return i18n._(msg`That is for another game. Open that game and import it there.`)
    case 'outdated':
      return i18n._(msg`That was made by a newer Mortar. Update Mortar to open it.`)
    case 'unconfirmed':
      return i18n._(msg`This needs your confirmation first.`)
    case 'external':
      return i18n._(
        msg`The author only allows this download on the source's own page. Download the file there and add it from your computer.`,
      )
    case 'malware':
      return i18n._(msg`The antivirus flagged this download, so Mortar did not install it.`)
    case 'process_denied':
      return i18n._(
        msg`The system would not let Mortar end the game. Close it from its own window or end it in your task manager.`,
      )
    case 'in_use':
      return i18n._(msg`A program is using that folder. Close it, then try again.`)
    case 'rate_limited':
      return i18n._(msg`The site is limiting how often Mortar may ask. Try again in a minute.`)
    case 'signed_out':
      return i18n._(msg`Sign in to this site in Settings, Accounts.`)
    default:
      return i18n._(msg`Something went wrong`)
  }
}

/** Brings the console tab of the current (or originating) game forward; false when no game is open. */
function openLog(): boolean {
  const nav = useNav.getState()
  const game = routeGame(nav.route)
  if (game === null) {
    return false
  }
  if (nav.route.name !== 'game') {
    nav.openGame(game)
  }
  useTab.getState().setTab('console')
  return true
}

/** Which log an error toast's Open log shows: the game's run log for a failure of a game run, else Mortar's own. */
type LogSource = 'game' | 'app'

/** Opens the log that holds the error: the game's console tab for a game run's failure while a game is open, else Mortar's own log file. */
function openLogFor(source: LogSource): void {
  if (source === 'game' && openLog()) {
    return
  }
  OpenAppLog().catch((e: unknown) =>
    toastError(i18n._(msg`Could not open Mortar's log`), e, {
      action: { label: i18n._(msg`Save diagnostics…`), run: () => openSettings('about') },
    }),
  )
}

// Every error toast offers a next step: the caller's own action, Retry for a repeatable one, Settings for
// permission and storage failures, else the log that holds the error.
function nextStep(e: unknown, retry: (() => unknown) | undefined, log: LogSource): ToastAction {
  const kind = kindOf(e)
  if (kind === 'permission' || kind === 'disk_full') {
    return { label: i18n._(msg`Open storage settings`), run: () => openSettings('storage') }
  }
  if (kind === 'signed_out') {
    return { label: i18n._(msg`Open accounts`), run: () => openSettings('accounts') }
  }
  if (kind === 'outdated') {
    return { label: i18n._(msg`Check for updates`), run: () => openSettings('updates') }
  }
  if (retry !== undefined) {
    return { label: i18n._(msg`Retry`), run: retry }
  }
  return { label: i18n._(msg`Open log`), run: () => openLogFor(log) }
}

/** The next step an error toast with no error object offers: Mortar's own log. */
export function logAction(): ToastAction {
  return nextStep(null, undefined, 'app')
}

/** A failure shown in place: the plain sentence to read, the cause for its title tooltip. */
export interface InlineError {
  message: string
  details: string
  /** The failure was a missing sign-in, which Retry cannot fix. */
  signedOut?: true
}

/** Plain sentence for a kind. Untagged errors use the generic sentence; raw Go text stays in errorDetails. */
export function errorMessage(e: unknown): string {
  return sentence(kindOf(e))
}

export function inlineError(e: unknown, message = errorMessage(e)): InlineError {
  return {
    message,
    details: errorDetails(e),
    ...(kindOf(e) === 'signed_out' ? { signedOut: true } : {}),
  }
}

/** `detail` is a line appended after the error's own text; `action` replaces the default next step; `retry` repeats the failed action. */
export function toastError(
  title: string,
  e: unknown,
  extra: { action?: ToastAction; detail?: string; retry?: () => unknown; log?: LogSource } = {},
): void {
  const details = [errorDetails(e), extra.detail ?? '']
    .filter((part) => part !== '' && part !== title)
    .join('\n')
  const action = extra.action ?? nextStep(e, extra.retry, extra.log ?? 'app')
  // An untagged error has no plain sentence of its own: the title names what failed and the detail its cause.
  const body = kindOf(e) === 'unknown' ? '' : errorMessage(e)
  useToasts.getState().push({
    kind: 'error',
    title,
    ...(body === '' ? {} : { body }),
    ...(details === '' ? {} : { detail: details }),
    action,
  })
}

export const reportError = (title: string, retry?: () => unknown) => (e: unknown) => {
  toastError(title, e, retry === undefined ? {} : { retry })
}

// A network failure is expected whenever a source is down, and the offline banner already says so. Locked: the keyring
// prompt is waiting on the user, and the unlock event retries what was deferred.
export const expectedFailure = (e: unknown) => kindOf(e) === 'network' || kindOf(e) === 'locked'

// The sink for a promise nobody awaits. Stores report their own failures, so this only fires for one they did not expect.
export const reportUnexpected = (e: unknown) => {
  if (expectedFailure(e)) {
    return
  }
  // Nothing named what was being done, so the cause's first line is the title rather than a generic sentence.
  const cause = errorDetails(e).split('\n', 1)[0]?.trim() ?? ''
  toastError(cause === '' ? errorMessage(null) : capitalised(cause), e)
}

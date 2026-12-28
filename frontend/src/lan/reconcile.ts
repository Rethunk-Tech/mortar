import { msg, plural } from '@lingui/core/macro'
import { Arrived } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/lan/service.ts'
import type { Result } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/sharesvc/models.ts'
import { Missing } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/sharesvc/service.ts'
import { i18n } from '../i18n/index.ts'
import { listNames } from '../i18n/list.ts'
import { useQueue } from '../queue/store.ts'
import { whenSettled } from '../share/importCompletion.ts'
import { useImportDialog } from '../share/store.ts'
import { reportUnexpected } from '../toasts/report.ts'
import { useToasts } from '../toasts/store.ts'

type Share = { id: number; game: string; payload: string; sender: string }

async function check(share: Share, result: Result, retry: () => void) {
  const { missing, leftOut } = await Missing(share.game, result.profile.id, share.payload)
  const notHere = missing ?? []
  const notSent = leftOut ?? []
  await Arrived(share.id, [...notHere, ...notSent])
  const count = notHere.length + notSent.length
  const sender = share.sender
  if (count === 0) {
    useToasts.getState().push({
      kind: 'success',
      title: i18n._(msg`Every mod ${sender} sent is here`),
    })
    return
  }
  const lines = [
    notHere.length > 0 && i18n._(msg`Not imported: ${{ names: listNames(notHere) }}`),
    notSent.length > 0 &&
      i18n._(msg`${{ sender }} could not send: ${{ names: listNames(notSent) }}`),
  ].filter(Boolean)
  useToasts.getState().push({
    kind: 'warning',
    sticky: true,
    title: i18n._(
      msg`${plural(count, {
        one: `# mod from ${sender} is missing`,
        other: `# mods from ${sender} are missing`,
      })}`,
    ),
    body: lines.join(' '),
    ...(notHere.length > 0 ? { action: { label: i18n._(msg`Retry`), run: retry } } : {}),
  })
}

/** Once the import settles, compares the profile with what was sent and tells both computers what is missing. */
export function reconcile(share: Share, result: Result, retry: () => void) {
  whenSettled(result, useQueue.getState().state.items ?? [], () => {
    check(share, result, retry).catch(reportUnexpected)
  })
}

/** Opens the import of the same share into the same profile again, which adds only what it lacks. */
export function reopen(share: Share, profileId: string, lan: object) {
  useImportDialog.getState().open({
    ...lan,
    profileId,
    data: share.payload,
    onImported: (result: Result) =>
      reconcile(share, result, () => reopen(share, result.profile.id, lan)),
  })
}

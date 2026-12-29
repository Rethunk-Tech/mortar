import { msg, plural } from '@lingui/core/macro'
import { useEffect, useRef } from 'react'
import type { OutgoingTransfer } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/lan/models.ts'
import { formatBytes } from '../i18n/bytes.ts'
import { i18n } from '../i18n/index.ts'
import { listNames } from '../i18n/list.ts'
import { useToasts } from '../toasts/store.ts'
import { useIncomingShares } from './incoming.ts'

const KINDS: Record<string, 'info' | 'success' | 'error'> = { sending: 'info', done: 'success' }

// Done, but the other computer still has to get some files from each mod's source.
const short = ({ state, skipped, checked, missing }: OutgoingTransfer) =>
  checked ? Boolean(missing?.length) : state === 'done' && Boolean(skipped)

// The other computer's comparison of its new profile with the one sent.
function checkedLine({ peer, profile, missing }: OutgoingTransfer): string {
  const names = missing ?? []
  if (names.length === 0) {
    return i18n._(msg`${peer} has every mod from ${profile}`)
  }
  const count = names.length
  const list = listNames(names)
  return i18n._(
    msg`${plural(count, {
      one: `${peer} is missing # mod from ${profile}: ${list}`,
      other: `${peer} is missing # mods from ${profile}: ${list}`,
    })}`,
  )
}

function lineOf(transfer: OutgoingTransfer): string {
  const { peer, profile, current, total, bytes, totalBytes, state, reason, skipped } = transfer
  if (transfer.checked) {
    return checkedLine(transfer)
  }
  if (short(transfer)) {
    const count = skipped ?? 0
    return i18n._(
      msg`${plural(count, {
        one: `# file for ${profile} could not be sent to ${peer}: this computer has no verified copy of it.`,
        other: `# files for ${profile} could not be sent to ${peer}: this computer has no verified copy of them.`,
      })}`,
    )
  }
  if (state === 'done') {
    return i18n._(msg`${peer} has all the files for ${profile}`)
  }
  if (state !== 'sending') {
    const why = state === 'cancelled' ? i18n._(msg`${peer} cancelled it`) : (reason ?? '')
    return why
      ? i18n._(msg`Sending to ${peer} stopped: ${why}`)
      : i18n._(msg`Sending to ${peer} stopped`)
  }
  const line = i18n._(msg`Sending to ${peer}: ${current} of ${total} files`)
  return totalBytes > 0 ? `${line} · ${formatBytes(bytes)} of ${formatBytes(totalBytes)}` : line
}

function closeToast(toasts: Map<number, number>, transfer: number) {
  const toast = toasts.get(transfer)
  if (toast !== undefined) {
    useToasts.getState().dismiss(toast)
    toasts.delete(transfer)
  }
}

// A paired computer pulling a sent profile's files is one toast per transfer, updated in place, so the sender
// keeps using Mortar meanwhile. A finished transfer clears itself; a failed one stays until dismissed.
export function OutgoingProgress() {
  const outgoing = useIncomingShares((shares) => shares.outgoing)
  const toastOf = useRef(new Map<number, number>())
  const lastState = useRef(new Map<number, string>())

  useEffect(() => {
    for (const transfer of Object.values(outgoing)) {
      const { state } = transfer
      // The comparison is news of its own: the copy's toast may have closed by then, and updating it would show nothing.
      const id = transfer.checked ? -transfer.id : transfer.id
      if (transfer.checked) {
        closeToast(toastOf.current, transfer.id)
      }
      const title = lineOf(transfer)
      const kind = short(transfer) ? 'warning' : (KINDS[state] ?? 'error')
      const toastId = toastOf.current.get(id)
      const finishedWell =
        state === 'done' && !short(transfer) && lastState.current.get(id) !== 'done'
      const sticky = finishedWell ? { sticky: false } : {}
      if (toastId === undefined) {
        toastOf.current.set(id, useToasts.getState().push({ kind, title, sticky: true }))
        if (finishedWell) {
          useToasts.getState().update(toastOf.current.get(id) ?? 0, sticky)
        }
      } else {
        useToasts.getState().update(toastId, { kind, title, ...sticky })
      }
      lastState.current.set(id, state)
    }
  }, [outgoing])
  return null
}

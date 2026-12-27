import { msg, plural } from '@lingui/core/macro'
import { Events } from '@wailsio/runtime'
import { create } from 'zustand'
import type {
  Arrival,
  Expired,
  OutgoingTransfer,
  Preparing,
  TransferProgress,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/lan/models.ts'
import {
  Dismiss,
  OutgoingTransfers,
  Pending,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/lan/service.ts'
import { i18n } from '../i18n/index.ts'
import { formatNumber } from '../i18n/numberFormat.ts'
import { reportUnexpected } from '../toasts/report.ts'
import { useToasts } from '../toasts/store.ts'

type IncomingState = {
  items: Arrival[]
  progress: Record<number, TransferProgress>
  add: (arrival: Arrival) => void
  removeById: (id: number) => void
  remove: (id: number) => boolean
  setProgress: (progress: TransferProgress) => void
  // What paired computers are pulling from this one, by transfer id.
  outgoing: Record<number, OutgoingTransfer>
  setOutgoing: (transfer: OutgoingTransfer) => void
}

let initialized = false

// A share the person already answered is gone from the list, so only one still waiting is worth a notification.
function notifyExpired(expired: Expired): void {
  if (!useIncomingShares.getState().remove(expired.id)) {
    return
  }
  useToasts.getState().push({
    kind: 'warning',
    title: i18n._(
      msg`A share from ${{ sender: expired.sender }} expired. Ask them to send it again.`,
    ),
  })
}

// The copy succeeded, but these files still come from each mod's source.
function notifySkipped({ done, skipped }: TransferProgress): void {
  if (!(done && skipped)) {
    return
  }
  useToasts.getState().push({
    kind: 'warning',
    title: i18n._(
      msg`${plural(skipped, {
        one: '# file could not be copied: the other computer has no verified copy of it.',
        other: '# files could not be copied: the other computer has no verified copy of them.',
      })}`,
    ),
  })
}

// One toast per computer while a share is hashed, which takes minutes for a big library and shows nothing else.
const preparing = new Map<string, number>()
// The sender reports every couple of seconds, so a silent one has quit or given up.
const PREPARING_SILENT_MS = 30_000
const silent = new Map<string, ReturnType<typeof setTimeout>>()

function endPreparing(key: string): void {
  clearTimeout(silent.get(key))
  const id = preparing.get(key)
  if (id !== undefined) {
    preparing.delete(key)
    useToasts.getState().dismiss(id)
  }
}

function notifyPreparing({ peer, incoming, current, total }: Preparing): void {
  const key = `${incoming}:${peer}`
  if (!incoming && current >= total) {
    endPreparing(key)
    return
  }
  const done = formatNumber(current, i18n.locale || 'en')
  const all = formatNumber(total, i18n.locale || 'en')
  let title = i18n._(msg`Preparing files for ${peer}: ${done} of ${all}`)
  if (incoming) {
    title =
      total > 0
        ? i18n._(msg`${peer} is preparing files for you: ${done} of ${all}`)
        : i18n._(msg`${peer} is preparing a share for you.`)
    clearTimeout(silent.get(key))
    silent.set(
      key,
      setTimeout(() => endPreparing(key), PREPARING_SILENT_MS),
    )
  }
  const id = preparing.get(key)
  if (id === undefined) {
    preparing.set(key, useToasts.getState().push({ kind: 'info', title, sticky: true }))
  } else {
    useToasts.getState().update(id, { title })
  }
}

async function initIncoming(): Promise<void> {
  if (initialized) {
    return
  }
  initialized = true
  Events.On('lan:preparing', (event) => {
    notifyPreparing(event.data)
  })
  Events.On('lan:arrived', (event) => {
    endPreparing(`true:${event.data.sender}`)
    useIncomingShares.getState().add(event.data)
  })
  Events.On('lan:expired', (event) => {
    notifyExpired(event.data)
  })
  Events.On('lan:transfer', (event) => {
    useIncomingShares.getState().setProgress(event.data)
    notifySkipped(event.data)
  })
  Events.On('lan:outgoing', (event) => {
    useIncomingShares.getState().setOutgoing(event.data)
  })
  for (const transfer of (await OutgoingTransfers()) ?? []) {
    useIncomingShares.getState().setOutgoing(transfer)
  }
  // The service keeps a share until it is answered (Dismiss), so the window reads without taking.
  for (const arrival of (await Pending()) ?? []) {
    useIncomingShares.getState().add(arrival)
  }
}

const useIncomingShares = create<IncomingState>((set, get) => ({
  items: [],
  progress: {},
  outgoing: {},
  add: (arrival) =>
    set((state) =>
      state.items.some((item) => item.id === arrival.id)
        ? state
        : { items: [...state.items, arrival] },
    ),
  // Answering a share also drops it from the service, which keeps it until then and would hand it to the window
  // again after a reload.
  removeById: (id) => {
    if (!get().items.some((item) => item.id === id)) {
      return
    }
    Dismiss(id).catch(reportUnexpected)
    set((state) => ({ items: state.items.filter((item) => item.id !== id) }))
  },
  remove: (id) => {
    const present = get().items.some((item) => item.id === id)
    set((state) => ({ items: state.items.filter((item) => item.id !== id) }))
    return present
  },
  setProgress: (progress) =>
    set((state) => ({ progress: { ...state.progress, [progress.id]: progress } })),
  setOutgoing: (transfer) =>
    set((state) => ({ outgoing: { ...state.outgoing, [transfer.id]: transfer } })),
}))

export { initIncoming, useIncomingShares }

import { msg } from '@lingui/core/macro'
import { Events } from '@wailsio/runtime'
import { create } from 'zustand'
import type {
  Failure,
  Offer,
  Stall,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/syncsvc/models.ts'
import {
  Failures,
  Offers,
  Stalled,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/syncsvc/service.ts'
import { i18n } from '../i18n/index.ts'
import { reportUnexpected } from '../toasts/report.ts'
import { useToasts } from '../toasts/store.ts'

const useSync = create<{
  offers: Offer[]
  stalled: Stall[]
  failures: Failure[]
  open: boolean
  setOpen: (open: boolean) => void
}>((set) => ({
  offers: [],
  stalled: [],
  failures: [],
  open: false,
  setOpen: (open) => set({ open }),
}))

const offerKey = (o: Pick<Offer, 'game' | 'remote'>) => `${o.game}/${o.remote}`

// Each change is announced once, by a notification that opens the dialog where it is answered.
function present(offers: Offer[]) {
  const before = new Set(useSync.getState().offers.map(offerKey))
  useSync.setState({ offers })
  for (const o of offers.filter((x) => !before.has(offerKey(x)))) {
    const title = o.conflict
      ? i18n._(msg`${{ name: o.name }} was changed on ${{ machine: o.machine }} and here`)
      : i18n._(msg`${{ name: o.name }} was changed on ${{ machine: o.machine }}`)
    useToasts.getState().push({
      kind: 'info',
      title,
      action: { label: i18n._(msg`Review`), run: () => useSync.getState().setOpen(true) },
    })
  }
}

// A profile waiting on another machine's file is announced once, so a sync that stopped is never silent.
function presentStalled(stalled: Stall[]) {
  const before = new Set(useSync.getState().stalled.map(offerKey))
  useSync.setState({ stalled })
  for (const st of stalled.filter((x) => !before.has(offerKey(x)))) {
    useToasts.getState().push({
      kind: 'info',
      title: i18n._(msg`${{ name: st.name }} is not syncing yet`),
      body: i18n._(msg`Waiting for ${{ machine: st.machine }}'s profile file to finish syncing`),
      action: { label: i18n._(msg`Review`), run: () => useSync.getState().setOpen(true) },
    })
  }
}

// One notification when sync starts failing; the sync folder setting keeps showing why until a scan succeeds.
function presentFailures(failures: Failure[]) {
  const before = useSync.getState().failures.length
  useSync.setState({ failures })
  const first = failures[0]
  if (before === 0 && first) {
    useToasts.getState().push({
      kind: 'error',
      title: i18n._(msg`Folder sync is failing`),
      body: first.error,
    })
  }
}

function initSync() {
  Events.On('sync:failed', (event) => presentFailures((event.data as Failure[] | null) ?? []))
  Failures()
    .then((failures) => presentFailures(failures ?? []))
    .catch(reportUnexpected)
  Events.On('sync:stalled', (event) => presentStalled((event.data as Stall[] | null) ?? []))
  Stalled()
    .then((stalled) => presentStalled(stalled ?? []))
    .catch(reportUnexpected)
  Events.On('sync:offers', (event) => present((event.data as Offer[] | null) ?? []))
  Offers()
    .then((offers) => present(offers ?? []))
    .catch(reportUnexpected)
}

export { initSync, useSync }

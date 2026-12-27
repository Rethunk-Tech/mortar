import { plural } from '@lingui/core/macro'
import {
  HistoryChange,
  type HistoryEvent,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/models.ts'
import { localDay } from '../i18n/localDay.ts'
import { historyLabel } from './historyLabel.ts'

const KIND_OF: Partial<Record<HistoryChange, HistoryKind>> = {
  [HistoryChange.ChangeAdded]: 'added',
  [HistoryChange.ChangeImported]: 'added',
  [HistoryChange.ChangeMoved]: 'added',
  [HistoryChange.ChangeMerged]: 'added',
  [HistoryChange.ChangeRemoved]: 'removed',
  [HistoryChange.ChangeUpdated]: 'updated',
  [HistoryChange.ChangeSourced]: 'updated',
  [HistoryChange.ChangeChannel]: 'updated',
  [HistoryChange.ChangeEnabled]: 'enabled',
  [HistoryChange.ChangeDisabled]: 'disabled',
  [HistoryChange.ChangeKnownGood]: 'knownGood',
  [HistoryChange.ChangeSettings]: 'settings',
  [HistoryChange.ChangeLaunch]: 'settings',
  [HistoryChange.ChangeLoader]: 'settings',
  [HistoryChange.ChangeInstall]: 'settings',
  [HistoryChange.ChangeSaves]: 'settings',
  [HistoryChange.ChangeConfigEdited]: 'settings',
  [HistoryChange.ChangeConfigReset]: 'settings',
  [HistoryChange.ChangeOptionSet]: 'settings',
  [HistoryChange.ChangePresetApplied]: 'settings',
}

export type HistoryKind =
  'added' | 'removed' | 'updated' | 'enabled' | 'disabled' | 'settings' | 'knownGood' | 'other'

// Which icon an entry gets.
export const historyKind = (ev: Pick<HistoryEvent, 'change'>): HistoryKind =>
  KIND_OF[ev.change] ?? 'other'

// One sentence for an entry. A change that touched several mods says how many of each kind; the rest use the
// event's own wording.
export function historySummary(
  ev: Parameters<typeof historyLabel>[0] & Partial<HistoryEvent>,
): string {
  const added = ev.added ?? 0
  const removed = ev.removed ?? 0
  const updated = ev.updated ?? 0
  if (ev.change !== HistoryChange.ChangeMods || added + removed + updated === 0) {
    return historyLabel(ev)
  }
  const parts: string[] = []
  if (added > 0) {
    parts.push(plural({ count: added }, { one: 'Added # mod', other: 'Added # mods' }))
  }
  if (removed > 0) {
    parts.push(plural({ count: removed }, { one: 'Removed # mod', other: 'Removed # mods' }))
  }
  if (updated > 0) {
    parts.push(plural({ count: updated }, { one: 'Updated # mod', other: 'Updated # mods' }))
  }
  return parts.join(' · ')
}

// Fewer single removals than this in a row stay as their own rows.
const MIN_RUN = 3

// Splits events into rows: a run of mods removed one by one is one row, every other event its own.
export function historyRuns<T extends Pick<HistoryEvent, 'change'>>(events: readonly T[]): T[][] {
  const runs: T[][] = []
  for (const ev of events) {
    const last = runs.at(-1)
    if (
      ev.change === HistoryChange.ChangeRemoved &&
      last?.[0]?.change === HistoryChange.ChangeRemoved
    ) {
      last.push(ev)
    } else {
      runs.push([ev])
    }
  }
  return runs.flatMap((run) => (run.length < MIN_RUN ? run.map((ev) => [ev]) : [run]))
}

export type HistoryDay<T> = {
  // The local calendar day, as YYYY-MM-DD.
  day: string
  label: 'today' | 'yesterday' | 'date'
  // The day's first event time, for wording a plain date.
  at: string
  events: T[]
}

// Newest-first events grouped by local day, each group saying whether it is today, yesterday or an older date.
export function historyDays<T extends { at: string | Date }>(
  events: readonly T[],
  now: Date = new Date(),
): HistoryDay<T>[] {
  const today = localDay(now)
  const yesterday = localDay(new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1))
  const days: HistoryDay<T>[] = []
  for (const ev of events) {
    const day = localDay(new Date(ev.at))
    const last = days.at(-1)
    if (last?.day === day) {
      last.events.push(ev)
    } else {
      let label: HistoryDay<T>['label'] = 'date'
      if (day === today) {
        label = 'today'
      } else if (day === yesterday) {
        label = 'yesterday'
      }
      days.push({ day, label, at: new Date(ev.at).toISOString(), events: [ev] })
    }
  }
  return days
}

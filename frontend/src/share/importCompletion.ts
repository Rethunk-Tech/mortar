import { msg, plural } from '@lingui/core/macro'
import type { Item } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/queue/models.ts'
import type { Result } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/sharesvc/models.ts'
import { i18n } from '../i18n/index.ts'
import { useToasts } from '../toasts/store.ts'

type ImportBatch = {
  name: string
  watch: BatchWatch
  pendingSettings: number
  showFailed: (batchId: string) => void
}

const batches = new Map<string, ImportBatch>()
// Batches whose result one summary toast reports, so their items get no toast of their own. Ids stay until the
// queue has listed the batch and then dropped it, so the last item after the summary went out is still quiet.
const summarized = new Set<string>()
const seenBatches = new Set<string>()
const settled = new Set(['done', 'failed', 'skipped', 'cancelled'])

function importCountsLine(counts: SettledImportCounts) {
  const count = counts.installed
  return [
    counts.installed > 0 &&
      i18n._(msg`${plural(count, { one: '# mod installed', other: '# mods installed' })}`),
    counts.failed > 0 && i18n._(msg`${{ failed: counts.failed }} failed`),
    counts.skipped > 0 && i18n._(msg`${{ skipped: counts.skipped }} skipped`),
  ]
    .filter(Boolean)
    .join(', ')
}

type SettledImportCounts = {
  installed: number
  failed: number
  skipped: number
  // The profile history events the batch's installs recorded.
  changes: string[]
}

type Row = Pick<Item, 'id' | 'state' | 'batchId'> & Partial<Pick<Item, 'change'>>

/** Reads a batch's queue snapshots and returns its counts once every item has settled. */
type BatchWatch = (items: readonly Row[]) => SettledImportCounts | undefined

/**
 * Follows a batch by the ids of the queue items Add returned. The queue drops its oldest finished items, so an
 * item that was listed and then is gone counts as the last state seen, or as skipped when it went unfinished.
 */
export function watchBatch(ids: readonly string[]): BatchWatch {
  const want = new Set(ids)
  const last = new Map<string, string>()
  const changes = new Set<string>()
  return (items) => {
    const listed = new Set<string>()
    for (const item of items) {
      if (want.has(item.id)) {
        last.set(item.id, item.state)
        listed.add(item.id)
        if (item.change) {
          changes.add(item.change)
        }
      }
    }
    const states: string[] = []
    for (const id of want) {
      const state = last.get(id)
      if (state === undefined) {
        return
      }
      states.push(listed.has(id) || settled.has(state) ? state : 'skipped')
    }
    if (states.some((state) => !settled.has(state))) {
      return
    }
    const installed = states.filter((state) => state === 'done').length
    const failed = states.filter((state) => state === 'failed').length
    return { installed, failed, skipped: states.length - installed - failed, changes: [...changes] }
  }
}

const waiting = new Set<(items: readonly Row[]) => boolean>()

/** Calls done once every queue item the import waits on has settled, at once when it waits on none. */
export function whenSettled(result: Result, current: readonly Row[], done: () => void) {
  if (!result.items?.length) {
    done()
    return
  }
  const watch = watchBatch(result.items)
  const check = (items: readonly Row[]) => {
    if (!watch(items)) {
      return false
    }
    done()
    return true
  }
  if (!check(current)) {
    waiting.add(check)
  }
}

export function trackImport(
  result: Result,
  showFailed: (batchId: string) => void,
  pendingSettings: number,
  current?: readonly Row[],
) {
  if (!(result.batchId && result.items?.length)) {
    return
  }
  summarized.add(result.batchId)
  batches.set(result.batchId, {
    name: result.profile.name,
    watch: watchBatch(result.items),
    pendingSettings,
    showFailed,
  })
  if (current) {
    observeImportState(current)
  }
}

/** Leaves the items of a batch whose caller reports the outcome in one toast out of the per-item install toasts. */
export function summarizeBatch(batchId: string) {
  summarized.add(batchId)
}

export function isSummarizedBatch(batchId: string): boolean {
  return batchId !== '' && summarized.has(batchId)
}

function dropSummarized(items: readonly Row[]) {
  const live = new Set<string>()
  for (const item of items) {
    if (item.batchId) {
      live.add(item.batchId)
      seenBatches.add(item.batchId)
    }
  }
  for (const id of batches.keys()) {
    live.add(id)
  }
  for (const id of [...summarized]) {
    if (live.has(id) || !seenBatches.has(id)) {
      continue
    }
    summarized.delete(id)
    seenBatches.delete(id)
  }
}

export function observeImportState(items: readonly Row[]) {
  for (const [batchId, batch] of batches) {
    const counts = batch.watch(items)
    if (counts) {
      useToasts.getState().push({
        kind: counts.failed > 0 ? 'warning' : 'success',
        title: i18n._(
          msg`Imported ${{ name: batch.name }}: ${{ counts: importCountsLine(counts) }}`,
        ),
        changes: counts.changes,
        ...(batch.pendingSettings > 0
          ? {
              body: i18n._(
                msg`${plural(
                  { count: batch.pendingSettings },
                  {
                    one: '# setting is still waiting for its mod to install.',
                    other: '# settings are still waiting for their mods to install.',
                  },
                )}`,
              ),
            }
          : {}),
        ...(counts.failed > 0
          ? {
              action: {
                label: i18n._(msg`Show failed`),
                run: () => batch.showFailed(batchId),
              },
            }
          : {}),
      })
      batches.delete(batchId)
    }
  }
  dropSummarized(items)
  for (const check of waiting) {
    if (check(items)) {
      waiting.delete(check)
    }
  }
}

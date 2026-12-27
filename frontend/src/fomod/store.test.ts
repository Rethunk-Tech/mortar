import { expect, mock, spyOn, test } from 'bun:test'
import { CancellablePromise } from '@wailsio/runtime'
import type { FomodAsk } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/models.ts'
import * as profile from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/service.ts'
import type { Item } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/queue/models.ts'
import { openWaiting, useFomod } from './store.ts'

test('a waiting download opens with its own target, and not again while it is open', async () => {
  const preview = spyOn(profile, 'FomodPreview').mockImplementation(() =>
    CancellablePromise.resolve({ source: {} } as FomodAsk),
  )
  const item = { id: 'q1', game: 'stardew', profileId: 'p2', fomodKey: 'k' } as Item
  openWaiting(item)
  await Bun.sleep(0)
  openWaiting(item)
  expect(preview.mock.calls).toEqual([['stardew', 'p2', 'k', {}]])
  expect(useFomod.getState().session?.queueId).toBe('q1')
  mock.restore()
})

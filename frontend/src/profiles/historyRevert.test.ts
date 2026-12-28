import { afterEach, expect, mock, test } from 'bun:test'
import * as profiles from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/service.ts'
import { stubBinding } from '../testing/stubBinding.ts'
import { errorMessage } from '../toasts/report.ts'
import { revertHistoryEvent } from './historyRevert.ts'

afterEach(() => mock.restore())

test('a failed revert keeps its kind and cause', async () => {
  stubBinding(profiles, 'Revert', () => {
    throw new Error('[disk_full] no space left')
  })
  const { error } = await revertHistoryEvent('stardew', 'p1', 'e1', [])
  expect(error?.message).toBe(errorMessage(new Error('[disk_full] x')))
  expect(error?.details).toContain('no space left')
})

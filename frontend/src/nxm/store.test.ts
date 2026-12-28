import { afterEach, expect, mock, spyOn, test } from 'bun:test'
import { Events, Window } from '@wailsio/runtime'
import * as nxm from '../../bindings/github.com/Rethunk-Tech/mortar/internal/nxmsvc/service.ts'
import * as notifications from '../../bindings/github.com/wailsapp/wails/v3/pkg/services/notifications/notificationservice.ts'
import { stubBinding } from '../testing/stubBinding.ts'
import { initNxm } from './store.ts'

afterEach(() => mock.restore())

test('a refused link notifies while Mortar is in the background', async () => {
  spyOn(Events, 'On').mockImplementation((() => () => undefined) as never)
  stubBinding(Window, 'IsMinimised', () => false)
  stubBinding(Window, 'IsFocused', () => false)
  stubBinding(nxm, 'Inbox', () => ({ arrivals: [], rejections: [{ id: 3, reason: 'expired' }] }))
  stubBinding(nxm, 'NotificationIcon', () => '')
  stubBinding(notifications, 'RegisterNotificationCategory', () => undefined)
  const sent = Promise.withResolvers<{ id: string }>()
  stubBinding(notifications, 'SendNotificationWithActions', (n: never) => sent.resolve(n))
  await initNxm()
  expect((await sent.promise).id).toBe('nxm-3')
})

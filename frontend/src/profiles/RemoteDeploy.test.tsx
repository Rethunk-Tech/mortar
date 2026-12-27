import { afterEach, expect, mock, test } from 'bun:test'
import { I18nProvider } from '@lingui/react'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import * as packsvc from '../../bindings/github.com/Rethunk-Tech/mortar/internal/packsvc/service.ts'
import { i18n } from '../i18n/index.ts'
import { stubBinding } from '../testing/stubBinding.ts'
import { RemoteHostSection } from './RemoteDeploy.tsx'

afterEach(() => {
  cleanup()
  mock.restore()
})

test('a failed connection test shows its cause without the wire tag', async () => {
  stubBinding(packsvc, 'RemoteSettings', () => ({
    host: 'farm.example',
    port: 22,
    protocol: 'sftp',
    username: 'robin',
    path: '/srv',
    pinned: false,
  }))
  stubBinding(packsvc, 'TestRemote', () => Promise.reject(new Error('[network] host is down')))
  render(
    <I18nProvider i18n={i18n}>
      <RemoteHostSection gameId="stardew" profileId="p1" />
    </I18nProvider>,
  )
  fireEvent.click(await screen.findByRole('button', { name: 'Test connection' }))
  expect(await screen.findByText('host is down')).toBeTruthy()
})

import { afterEach, expect, mock, test } from 'bun:test'
import { I18nProvider } from '@lingui/react'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import * as gamesvc from '../../bindings/github.com/Rethunk-Tech/mortar/internal/game/service.ts'
import type { Arrival } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/lan/models.ts'
import * as lansvc from '../../bindings/github.com/Rethunk-Tech/mortar/internal/lan/service.ts'
import { i18n } from '../i18n/index.ts'
import { stubBinding } from '../testing/stubBinding.ts'
import { IncomingPrompt } from './IncomingPrompt.tsx'
import { useIncomingShares } from './incoming.ts'

afterEach(() => {
  cleanup()
  mock.restore()
  useIncomingShares.setState({ items: [] })
})

test('a failed copy shows its detail as text, under the catalog name of the game', async () => {
  stubBinding(gamesvc, 'List', () => [{ id: 'stardew', name: 'Stardew Valley' }])
  const arrival = { id: 1, game: 'stardew', sender: 'Robin', profileName: 'Farm', paired: true }
  stubBinding(lansvc, 'Pending', () => [arrival])
  stubBinding(lansvc, 'Transfer', () => Promise.reject(new Error('[network] connection reset')))
  useIncomingShares.setState({ items: [arrival as Arrival] })
  render(
    <I18nProvider i18n={i18n}>
      <IncomingPrompt />
    </I18nProvider>,
  )
  expect(await screen.findByText('Robin sent you Farm (Stardew Valley)')).toBeTruthy()
  fireEvent.click(screen.getByRole('button', { name: 'Import as new profile' }))
  await waitFor(() => {
    expect(screen.getByText('connection reset')).toBeTruthy()
  })
})

import { afterEach, beforeEach, expect, mock, test } from 'bun:test'
import { I18nProvider } from '@lingui/react'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import * as gamesvc from '../../bindings/github.com/Rethunk-Tech/mortar/internal/game/service.ts'
import type { Arrival } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/lan/models.ts'
import * as lansvc from '../../bindings/github.com/Rethunk-Tech/mortar/internal/lan/service.ts'
import * as sharesvc from '../../bindings/github.com/Rethunk-Tech/mortar/internal/sharesvc/service.ts'
import { i18n } from '../i18n/index.ts'
import { useProfiles } from '../profiles/store.ts'
import { useImportDialog } from '../share/store.ts'
import { stubBinding } from '../testing/stubBinding.ts'
import { IncomingPrompt } from './IncomingPrompt.tsx'
import { useIncomingShares } from './incoming.ts'

const reset = () => useImportDialog.setState({ request: null, waiting: null })
beforeEach(reset)
afterEach(() => {
  cleanup()
  mock.restore()
  useIncomingShares.setState({ items: [] })
  useProfiles.setState({ game: null })
  reset()
})

test('a failed copy shows its detail as text, under the catalog name of the game', async () => {
  stubBinding(gamesvc, 'List', () => [])
  useProfiles.setState({ game: { id: 'stardew', name: 'Stardew Valley' } as never })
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
  fireEvent.click(await screen.findByRole('button', { name: 'Import as new profile' }))
  await waitFor(() => {
    expect(screen.getByText('connection reset')).toBeTruthy()
  })
})

test('closing the import without importing keeps the share', async () => {
  const arrival = { id: 2, game: 'stardew', sender: 'Robin', profileName: 'Farm', payload: 'x' }
  stubBinding(lansvc, 'Pending', () => [arrival])
  stubBinding(lansvc, 'Dismiss', () => undefined)
  const holds: boolean[] = []
  stubBinding(lansvc, 'Hold', (_id: number, held: boolean) => {
    holds.push(held)
  })
  stubBinding(sharesvc, 'Discard', () => undefined)
  useProfiles.setState({ game: { id: 'stardew' } as never })
  useIncomingShares.setState({ items: [arrival as Arrival] })
  render(
    <I18nProvider i18n={i18n}>
      <IncomingPrompt />
    </I18nProvider>,
  )
  fireEvent.click(await screen.findByRole('button', { name: 'Import as new profile' }))
  await waitFor(() => {
    expect(useImportDialog.getState().request?.seed).toBe('x')
  })
  await waitFor(() => expect(holds).toEqual([true]))
  useImportDialog.getState().close()
  expect(useIncomingShares.getState().items).toHaveLength(1)
  await waitFor(() => expect(holds).toEqual([true, false]))
  fireEvent.click(await screen.findByRole('button', { name: 'Import as new profile' }))
  await waitFor(() => {
    expect(useImportDialog.getState().request?.seed).toBe('x')
  })
  useImportDialog.getState().request?.onImported?.({} as never)
  expect(useIncomingShares.getState().items).toHaveLength(0)
  useImportDialog.getState().close()
})

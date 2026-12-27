import { afterEach, expect, mock, test } from 'bun:test'
import { I18nProvider } from '@lingui/react'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import * as profilesvc from '../../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/service.ts'
import { i18n } from '../../i18n/index.ts'
import { stubBinding } from '../../testing/stubBinding.ts'
import { useToasts } from '../../toasts/store.ts'
import { UndoAllConfirm } from './UndoAllConfirm.tsx'
import { useUndoAll } from './undoAll.ts'

afterEach(() => {
  cleanup()
  mock.restore()
  useToasts.setState({ toasts: [] })
})

test('a failed restore closes the question and offers Retry', async () => {
  stubBinding(profilesvc, 'Revert', () => Promise.reject(new Error('disk gone')))
  useUndoAll.setState({
    target: { game: 'stardew', profileId: 'p1', beforeId: 'e1', later: [] },
  })
  render(
    <I18nProvider i18n={i18n}>
      <UndoAllConfirm />
    </I18nProvider>,
  )
  fireEvent.click(screen.getByRole('button', { name: 'Undo all' }))
  await waitFor(() => {
    expect(useToasts.getState().toasts.at(-1)?.action?.label).toBe('Retry')
  })
  expect(useUndoAll.getState().target).toBeNull()
})

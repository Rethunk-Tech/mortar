import { afterEach, expect, mock, test } from 'bun:test'
import { cleanup, renderHook, waitFor } from '@testing-library/react'
import type { Profile } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/models.ts'
import * as profilesvc from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/service.ts'
import { stubBinding } from '../testing/stubBinding.ts'
import { useProfileModFacts } from './listFigures.ts'

const answers: Record<string, Record<string, { kind: string }>> = {
  a: { 'x:1': { kind: 'a' } },
  b: { 'x:2': { kind: 'b' } },
}

afterEach(() => {
  cleanup()
  mock.restore()
})

const profile = (id: string) => ({ id, entries: [] }) as unknown as Profile

test('switching profile never draws the other profile facts, and switching back draws its own at once', async () => {
  stubBinding(profilesvc, 'ModFacts', (_game: string, id: string) => answers[id])
  const { result, rerender } = renderHook(({ id }) => useProfileModFacts('g', profile(id)), {
    initialProps: { id: 'a' },
  })
  await waitFor(() => expect(Object.keys(result.current)).toEqual(['x:1']))
  rerender({ id: 'b' })
  expect(result.current).toEqual({})
  await waitFor(() => expect(Object.keys(result.current)).toEqual(['x:2']))
  rerender({ id: 'a' })
  expect(Object.keys(result.current)).toEqual(['x:1'])
})

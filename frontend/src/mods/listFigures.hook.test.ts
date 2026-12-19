import { afterAll, expect, mock, test } from 'bun:test'
import type { Profile } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/models.ts'

const answers: Record<string, Record<string, { kind: string }>> = {
  a: { 'x:1': { kind: 'a' } },
  b: { 'x:2': { kind: 'b' } },
}
mock.module('../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/service.ts', () => ({
  ModFacts: (_game: string, id: string) => Promise.resolve(answers[id]),
}))
const testing = await import('@testing-library/react')
const { useProfileModFacts } = await import('./listFigures.ts')

afterAll(() => {
  testing.cleanup()
})

const profile = (id: string) => ({ id, entries: [] }) as unknown as Profile

test('switching profile never draws the other profile facts, and switching back draws its own at once', async () => {
  const { result, rerender } = testing.renderHook(
    ({ id }) => useProfileModFacts('g', profile(id)),
    {
      initialProps: { id: 'a' },
    },
  )
  await testing.waitFor(() => expect(Object.keys(result.current)).toEqual(['x:1']))
  rerender({ id: 'b' })
  expect(result.current).toEqual({})
  await testing.waitFor(() => expect(Object.keys(result.current)).toEqual(['x:2']))
  rerender({ id: 'a' })
  expect(Object.keys(result.current)).toEqual(['x:1'])
})

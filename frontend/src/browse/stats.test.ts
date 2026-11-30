import { expect, test } from 'bun:test'
import { i18n } from '@lingui/core'
import { popularityIcon, popularitySortLabel, popularityWording } from './stats.ts'

i18n.load('en', {})
i18n.activate('en')

test('installed-card popularity uses the source metric, not endorsement copy', () => {
  expect(popularityIcon('thunderstore')).toBe('like')
  expect(popularityWording('thunderstore', 4)).toContain('like')
  expect(popularityWording('modio', 4)).toContain('rating')
  for (const source of ['thunderstore', 'modio']) {
    expect(popularityWording(source, 4)).not.toContain('endorsement')
  }
})

test('endorsements sort label follows the same source metric', () => {
  expect(popularitySortLabel('thunderstore')).toContain('top rated')
  expect(popularitySortLabel('paradox')).toContain('top rated')
  expect(popularitySortLabel('modio')).toContain('top rated')
  expect(popularitySortLabel('modrinth')).toContain('followed')
  expect(popularitySortLabel('vsmoddb')).toContain('followed')
  expect(popularitySortLabel('curseforge')).toContain('popular')
  expect(popularitySortLabel('nexus')).toContain('endorsed')
})

import { plural } from '@lingui/core/macro'
import { useLingui } from '@lingui/react/macro'
import { sourceLabel } from '../brand/sources/sourceLabel.ts'
import type { LeftOutGroup, LeftOutId } from './methods.ts'

// What one reason leaves out, and what would let it in.
export function useLeftOutTitle() {
  const { t } = useLingui()
  return ({ id, count }: Pick<LeftOutGroup, 'id' | 'count'>): { title: string; hint: string } => {
    const source = sourceLabel('nexus')
    const titles: Record<LeftOutId, { title: string; hint: string }> = {
      page: {
        title: t`${plural({ count }, { one: '# needs', other: '# need' })} a ${{ source }} page`,
        hint: t`Set the page to include them`,
      },
      local: {
        title: plural(
          { count },
          { one: '# is only on this computer', other: '# are only on this computer' },
        ),
        hint: t`Only a paired computer gets them`,
      },
      unknown: {
        title: plural({ count }, { one: '# has no known source', other: '# have no known source' }),
        hint: t`Only a paired computer gets them`,
      },
      off: {
        title: plural({ count }, { one: '# is disabled', other: '# are disabled' }),
        hint: t`Enable Disabled mods to include them`,
      },
      option: {
        title: plural(
          { count },
          { one: '# is a library or supporting mod', other: '# are libraries or supporting mods' },
        ),
        hint: t`The other person's Mortar adds the ones it needs`,
      },
      dev: {
        title: plural({ count }, { one: '# is a test helper', other: '# are test helpers' }),
        hint: t`Develop added them, and they stay on this computer`,
      },
    }
    return titles[id]
  }
}

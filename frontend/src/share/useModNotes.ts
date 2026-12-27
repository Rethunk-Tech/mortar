import { useLingui } from '@lingui/react/macro'
import type { Mod } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/sharesvc/models.ts'
import { sourceLabel } from '../brand/sources/sourceLabel.ts'
import { formatKb } from '../i18n/bytes.ts'
import { lowerFirst } from '../i18n/lowerFirst.ts'
import { formatAuthors } from '../mods/authorNormalize.ts'
import { needsCurseForgeKey, needsItchFile, needsModioToken, needsPatreonFile } from './logic.ts'

// What the receiver must set up before a mod's source can supply its file.
function useSourceNeed() {
  const { t } = useLingui()
  return (mod: Mod) => {
    if (needsPatreonFile(mod)) {
      return t`Needs a file from its ${{ source: sourceLabel('patreon') }} post`
    }
    if (needsItchFile(mod)) {
      return t`Needs a file from its ${{ source: sourceLabel('itch') }} page`
    }
    if (needsCurseForgeKey(mod)) {
      return t`Needs a ${{ source: sourceLabel('curseforge') }} key, or the file from its page`
    }
    if (needsModioToken(mod)) {
      return t`Needs your ${{ source: sourceLabel('modio') }} access token in Settings, Accounts`
    }
    return ''
  }
}

/** The line under a mod's name in the import preview. */
export function useModNotes() {
  const { t } = useLingui()
  const sourceNeed = useSourceNeed()
  return (mod: Mod) =>
    [
      formatAuthors(mod.author),
      mod.state !== 'installed' && mod.sizeKb > 0 ? formatKb(mod.sizeKb) : '',
      mod.state === 'dependency' ? t`Dependency` : '',
      mod.state === 'later' ? t`Check later` : '',
      mod.different ? t`different file` : '',
      mod.unverified ? t`unverified until downloaded` : '',
      mod.site === 'local' && !mod.enabled ? lowerFirst(t`Disabled`) : '',
      sourceNeed(mod),
      mod.filesFrom === 'code' ? t`program files from this code` : '',
      mod.filesFrom === 'computer' ? t`copied from this computer` : '',
    ]
      .filter(Boolean)
      .join(' · ')
}

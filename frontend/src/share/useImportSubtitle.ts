import { plural } from '@lingui/core/macro'
import { useLingui } from '@lingui/react/macro'
import { formatKb } from '../i18n/bytes.ts'
import { modsLabel } from '../i18n/counts.ts'
import { listNames } from '../i18n/list.ts'
import { carriedBy, type ShownPreview, type Summary } from './logic.ts'

/** The line under the profile's name: how much it brings and what travels beside the mods. */
export function useImportSubtitle() {
  const { t, i18n } = useLingui()
  return (preview: ShownPreview, summary: Summary): string => {
    const size = formatKb(summary.sizeKb)
    const labels = {
      notes: t`Notes`.toLocaleLowerCase(i18n.locale),
      configFiles: '',
      problemChoices: t`Problem choices`.toLocaleLowerCase(i18n.locale),
    }
    // The settings count below already names the config files.
    const carried = carriedBy(preview)
      .filter((c) => c !== 'configFiles')
      .map((c) => labels[c])
    return [
      modsLabel(preview.mods.length),
      // A mod whose source reports no size adds 0, so a 0 total means unknown rather than nothing to fetch.
      summary.sizeKb > 0 ? t`about ${size} to download` : '',
      preview.settings > 0
        ? plural(
            { count: preview.settings },
            {
              one: 'with # settings file, written once its mod is installed',
              other: 'with # settings files, written once their mods are installed',
            },
          )
        : '',
      carried.length > 0 ? t`Includes: ${{ names: listNames(carried) }}` : '',
    ]
      .filter(Boolean)
      .join(' · ')
  }
}

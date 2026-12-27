import { useLingui } from '@lingui/react/macro'
import { useLoaded } from '@rethunk/react-load-hooks'
import { CalendarDays, FolderOpen, Play, Save, Server, Terminal } from 'lucide-react'
import type { ComponentProps, ReactNode } from 'react'
import { ServerSettings as ReadForm } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/packsvc/service.ts'
import type { Profile } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/models.ts'
import { useGameInfo } from '../games/info.ts'
import { ShareRow, ShareRows } from '../share/ShareRow.tsx'
import { reportUnexpected } from '../toasts/report.ts'
import { GameFolderPage, ModVersionsPage } from './GameVersionRows.tsx'
import { gameFolderOf } from './gameFolder.ts'
import { LaunchOptionsBlock } from './LaunchOptionsBlock.tsx'
import { LaunchPresetsBlock } from './LaunchPresetsBlock.tsx'
import { LoaderPicker } from './LoaderPicker.tsx'
import { SeparateSavesRow } from './SeparateSavesRow.tsx'
import { ServerModeRow } from './ServerModeRow.tsx'
import { ServerSettings } from './ServerSettings.tsx'
import type { LaunchPage, useLaunchPage } from './useLaunchPage.ts'

const ICON = 22

/** Edit profile's Launch tab: a row per setting showing what is set, each opening its own page. */
export function LaunchPanel({
  profile,
  pages: { page, last, titles, show },
  fields,
}: {
  profile: Profile
  pages: ReturnType<typeof useLaunchPage>
  fields: ComponentProps<typeof LaunchOptionsBlock>
}) {
  const { t } = useLingui()
  const { gameId, launchOptions, launchPrefix, launchEnv } = fields
  const ids = { gameId, profileId: profile.id }
  const hasSaves = useGameInfo(gameId)?.hasSaves ?? false
  const { data: hasServer } = useLoaded(
    () => ReadForm(gameId, profile.id).then((form) => Boolean(form?.clients)),
    [gameId, profile.id],
    false,
    reportUnexpected,
  )
  const install = profile.install ?? ''
  const modsUpTo = profile.modsUpTo ?? ''
  const separate = profile.separateSaves ?? false
  if (page !== null) {
    const bodies: Record<LaunchPage, ReactNode> = {
      folder: <GameFolderPage {...ids} install={install} />,
      versions: <ModVersionsPage {...ids} modsUpTo={modsUpTo} />,
      saves: <SeparateSavesRow {...ids} on={separate} />,
      options: <LaunchOptionsBlock {...fields} />,
      presets: (
        <LaunchPresetsBlock
          {...ids}
          launchOptions={launchOptions}
          launchPrefix={launchPrefix}
          launchEnv={launchEnv}
        />
      ),
      server: <ServerSettings {...ids} />,
    }
    return bodies[page]
  }
  const preset = profile.launchPresets?.find((p) => p.id === profile.defaultLaunchPreset)
  const row = (id: LaunchPage, icon: ReactNode, value = '') => (
    <ShareRow
      icon={icon}
      title={titles[id]}
      value={value}
      opens={true}
      autoFocus={last === id}
      onClick={() => show(id)}
    />
  )
  return (
    <>
      <LoaderPicker {...ids} loader={profile.loader ?? ''} />
      <ServerModeRow {...ids} on={profile.server ?? false} />
      <ShareRows label={t`Launch`}>
        {row('folder', <FolderOpen size={ICON} />, gameFolderOf(install) || t`Selected install`)}
        {row('versions', <CalendarDays size={ICON} />, modsUpTo || t`No limit`)}
        {hasSaves ? row('saves', <Save size={ICON} />, separate ? t`Separate` : t`Shared`) : null}
        {row(
          'options',
          <Terminal size={ICON} />,
          [launchEnv, launchPrefix, launchOptions].filter(Boolean).join(' ') || t`None`,
        )}
        {row('presets', <Play size={ICON} />, preset?.name ?? t`Standard`)}
        {hasServer ? row('server', <Server size={ICON} />) : null}
      </ShareRows>
    </>
  )
}

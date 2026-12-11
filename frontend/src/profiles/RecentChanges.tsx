import { useLingui } from '@lingui/react/macro'
import { Box, ButtonBase, Typography } from '@mui/material'
import { memo, useState } from 'react'
import { RecentHistory } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/service.ts'
import { When } from '../i18n/When.tsx'
import { useLastGood } from '../shell/useLastGood.ts'
import { space } from '../theme/density.ts'
import { reportUnexpected } from '../toasts/report.ts'
import { HistoryDialog } from './HistoryPanel.tsx'
import { historyLabel } from './historyLabel.ts'
import { useProfiles } from './store.ts'

const SHOWN = 8

/** The newest changes across the game's profiles; a row opens its profile's history. Drawn from the last read at once, refreshed behind it. */
export const RecentChanges = memo(function RecentChangesView({ game }: { game: string }) {
  const { t } = useLingui()
  const profiles = useProfiles((s) => s.profiles)
  const [opened, setOpened] = useState<string | null>(null)
  const { data } = useLastGood(
    `recent-changes:${game}`,
    async () => (await RecentHistory(game)) ?? [],
    [game, profiles],
    { onError: reportUnexpected },
  )
  if (!data || data.length === 0) {
    return null
  }
  return (
    <Box
      component="section"
      aria-label={t`Recent changes`}
      sx={{
        display: 'flex',
        flexDirection: 'column',
        gap: space.gap,
        p: space.pad,
        bgcolor: 'var(--mortar-panel)',
        borderRadius: '8px',
      }}
    >
      <Typography
        component="h2"
        sx={{ fontSize: 'large.fontSize', fontWeight: 700 }}
      >{t`Recent changes`}</Typography>
      {data.slice(0, SHOWN).map((ev) => {
        const label = `${ev.profileName}: ${historyLabel(ev)}`
        return (
          <ButtonBase
            key={`${ev.profileId}/${ev.id}`}
            onClick={() => setOpened(ev.profileId)}
            title={label}
            sx={{
              display: 'block',
              textAlign: 'left',
              minWidth: 0,
              borderRadius: '6px',
              px: 0.5,
              '&:hover': { bgcolor: 'action.hover' },
            }}
          >
            <Typography noWrap={true} sx={{ fontSize: 'base.fontSize' }}>
              {label}
            </Typography>
            <Typography sx={{ fontSize: 'small.fontSize', color: 'text.secondary' }}>
              <When value={ev.at} />
            </Typography>
          </ButtonBase>
        )
      })}
      {opened === null ? null : (
        <HistoryDialog profileId={opened} open={true} onClose={() => setOpened(null)} />
      )}
    </Box>
  )
})

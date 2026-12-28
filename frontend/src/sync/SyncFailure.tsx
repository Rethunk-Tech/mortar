import { useLingui } from '@lingui/react/macro'
import { Typography } from '@mui/material'
import { useSettings } from '../settings/store.ts'
import { useSync } from './store.ts'

// Why sync is failing: for a game with its own folder, or without a game for every game on the shared one.
export function SyncFailure({ game }: { game?: string }) {
  const { t } = useLingui()
  const games = useSettings((s) => s.games)
  const failure = useSync((s) =>
    s.failures.find((f) => (game ? f.game === game : games?.[f.game]?.syncMode !== 'own')),
  )
  if (!failure) {
    return null
  }
  const reason = failure.error
  return (
    <Typography variant="body2" color="error" role="status" sx={{ flexBasis: '100%' }}>
      {t`Sync is failing: ${reason}`}
    </Typography>
  )
}

import { useLingui } from '@lingui/react/macro'
import { Box, LinearProgress, Typography } from '@mui/material'
import { Events } from '@wailsio/runtime'
import { useEffect, useState } from 'react'
import type { PreviewProgress } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/sharesvc/models.ts'
import { formatNumber } from '../i18n/numberFormat.ts'
import { space } from '../theme/density.ts'

// A received profile has nothing to choose: until its preview is ready, this says how far the check is.
export function ReadingProgress() {
  const { t, i18n } = useLingui()
  const [progress, setProgress] = useState<PreviewProgress | null>(null)
  useEffect(() => Events.On('share:preview-progress', (event) => setProgress(event.data)), [])
  const looking = progress !== null && progress.done < progress.total
  const done = formatNumber(progress?.done ?? 0, i18n.locale)
  const total = formatNumber(progress?.total ?? 0, i18n.locale)
  return (
    <Box sx={{ px: 3, py: space.pad, display: 'flex', flexDirection: 'column', gap: space.gap }}>
      <Typography>
        {looking ? t`Checking mods: ${done} of ${total}` : t`Checking the mods in this profile…`}
      </Typography>
      {looking ? (
        <LinearProgress
          variant="determinate"
          value={(progress.done / progress.total) * 100}
          aria-label={t`Checking mods`}
        />
      ) : null}
    </Box>
  )
}

import { useLingui } from '@lingui/react/macro'
import { Box, Button, Typography } from '@mui/material'
import { useState } from 'react'
import { SetLanSharing } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/settings/service.ts'
import { SendPanel } from '../lan/SendPanel.tsx'
import { useSettings } from '../settings/store.ts'
import { reportError } from '../toasts/report.ts'
import { SharePage } from './ShareRow.tsx'
import type { ShareBuild } from './useShareBuild.ts'

export function NearbyPage({
  built,
  onSent,
}: {
  built: ShareBuild
  onSent: (to: { name: string; paired: boolean }) => void
}) {
  const { t } = useLingui()
  const lanSharing = useSettings((s) => s.lanSharing)
  const [enabling, setEnabling] = useState(false)
  const { game, profileId, include, info } = built
  if (lanSharing) {
    return (
      <SendPanel
        game={game}
        profileId={profileId}
        include={include}
        mods={info.mods}
        pairedMods={info.paired}
        onSent={onSent}
      />
    )
  }
  return (
    <SharePage>
      <Typography
        sx={{ fontSize: 'lead.fontSize', fontWeight: 600 }}
      >{t`Enable sharing nearby?`}</Typography>
      <Typography sx={{ fontSize: 'medium.fontSize', color: 'text.secondary' }}>
        {t`Other Mortar users on your network can find this computer and send you profiles. Turn it off again in Settings › General.`}
      </Typography>
      <Box>
        <Button
          variant="contained"
          disabled={enabling}
          onClick={() => {
            setEnabling(true)
            SetLanSharing(true)
              .catch(reportError(t`Could not enable sharing nearby`))
              .finally(() => setEnabling(false))
          }}
        >
          {t`Enable and continue`}
        </Button>
      </Box>
    </SharePage>
  )
}

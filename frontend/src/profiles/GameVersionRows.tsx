import { useLingui } from '@lingui/react/macro'
import { Box, Button, Typography } from '@mui/material'
import { useLoaded } from '@rethunk/react-load-hooks'
import { useState } from 'react'
import { PickFolder } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/picker/service.ts'
import {
  CanGetOlderVersion,
  SetGameFolder,
  SetModsUpTo,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/service.ts'
import { TextInput } from '../shell/dialog/FormDialog.tsx'
import { space } from '../theme/density.ts'
import { reportError, reportUnexpected } from '../toasts/report.ts'
import { gameFolderOf } from './gameFolder.ts'
import { OlderVersionDialog } from './OlderVersionDialog.tsx'
import { useProfiles } from './store.ts'

/** The profile's game folder: the selected install, or an old copy of the game. Saved as it is changed. */
export function GameFolderPage({
  gameId,
  profileId,
  install,
}: {
  gameId: string
  profileId: string
  install: string
}) {
  const { t } = useLingui()
  const replace = useProfiles((s) => s.replace)
  const [asking, setAsking] = useState(false)
  const { data: steam } = useLoaded(() => CanGetOlderVersion(gameId), [gameId], false)
  const folder = gameFolderOf(install)
  const setFolder = (dir: string) =>
    SetGameFolder(gameId, profileId, dir)
      .then((p) => p && replace(p))
      .catch(reportError(t`Could not use that folder`))
  return (
    <>
      <Box sx={{ display: 'flex', flexDirection: 'column', gap: 0.5 }}>
        <Typography sx={{ fontWeight: 600, overflowWrap: 'anywhere' }}>
          {folder || t`Selected install`}
        </Typography>
        <Typography sx={{ fontSize: 'medium.fontSize', color: 'text.secondary' }}>
          {folder
            ? t`This profile runs the game from this folder, an older copy, instead of the selected install.`
            : t`To run this profile on an older copy of the game, choose its folder.`}
        </Typography>
      </Box>
      <Box sx={{ display: 'flex', flexWrap: 'wrap', gap: space.gap }}>
        <Button
          variant="outlined"
          onClick={() => {
            PickFolder(t`Choose the game folder`)
              .then((dir) => {
                if (dir) {
                  setFolder(dir)
                }
              })
              .catch(reportUnexpected)
          }}
        >
          {t`Choose folder…`}
        </Button>
        {folder ? (
          <Button variant="outlined" onClick={() => setFolder('')}>
            {t`Use the selected install`}
          </Button>
        ) : null}
        {steam ? (
          <Button variant="outlined" onClick={() => setAsking(true)}>
            {t`Get an older version…`}
          </Button>
        ) : null}
      </Box>
      <OlderVersionDialog
        gameId={gameId}
        profileId={profileId}
        open={asking}
        onClose={() => setAsking(false)}
      />
    </>
  )
}

/** The date no installed mod version may be newer than, saved as it is changed. */
export function ModVersionsPage({
  gameId,
  profileId,
  modsUpTo,
}: {
  gameId: string
  profileId: string
  modsUpTo: string
}) {
  const { t } = useLingui()
  const replace = useProfiles((s) => s.replace)
  return (
    <TextInput
      label={t`Mod versions up to`}
      type="date"
      value={modsUpTo}
      onChange={(date) => {
        SetModsUpTo(gameId, profileId, date)
          .then((p) => p && replace(p))
          .catch(reportError(t`Could not save the date`))
      }}
      hint={t`Installs from Browse and updates pick the newest version released on or before this date. Mods from sites that list no dates are not filtered.`}
    />
  )
}

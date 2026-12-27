import { useLingui } from '@lingui/react/macro'
import { Button, LinearProgress, Typography } from '@mui/material'
import { Events } from '@wailsio/runtime'
import { useEffect, useState } from 'react'
import { AppDialog, DialogFooter } from '../shell/dialog/AppDialog.tsx'
import { space } from '../theme/density.ts'
import { useBackupRun } from './backupRun.ts'

const FULL = 100
type Progress = { done: number; total: number }

// Shows once the first progress arrives, so it never sits behind the file picker.
export function BackupRunDialog() {
  const { t } = useLingui()
  const kind = useBackupRun((s) => s.kind)
  const cancel = useBackupRun((s) => s.cancel)
  const [progress, setProgress] = useState<Progress | null>(null)
  useEffect(() => {
    setProgress(null)
    if (kind === null) {
      return
    }
    return Events.On('packs:backup-progress', (event) => setProgress(event.data as Progress))
  }, [kind])
  if (kind === null || progress === null) {
    return null
  }
  const percent = progress.total === 0 ? 0 : (FULL * progress.done) / progress.total
  return (
    <AppDialog
      open={true}
      onClose={() => undefined}
      title={kind === 'backup' ? t`Backing up…` : t`Restoring…`}
      footer={
        <DialogFooter>
          <Button onClick={cancel}>{t`Cancel`}</Button>
        </DialogFooter>
      }
    >
      <LinearProgress variant="determinate" value={percent} />
      <Typography sx={{ mt: space.gap, fontVariantNumeric: 'tabular-nums' }}>
        {t`${{ done: progress.done }} of ${{ total: progress.total }}`}
      </Typography>
    </AppDialog>
  )
}

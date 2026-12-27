import { useLingui } from '@lingui/react/macro'
import { Typography } from '@mui/material'
import { Events } from '@wailsio/runtime'
import { useEffect, useState } from 'react'
import {
  ApprovePair,
  DeclinePair,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/lan/service.ts'
import { ConfirmationDialog } from '../shell/dialog/ConfirmationDialog.tsx'
import { space } from '../theme/density.ts'
import { MONO } from '../theme/theme.ts'
import { reportUnexpected, toastError } from '../toasts/report.ts'
import { useToasts } from '../toasts/store.ts'
import { cancelled, closeMatch, useMatch } from './match.ts'

/** Asks both people whether their screens show the same number, which pairs the two computers without a code. */
export function MatchPrompt() {
  const { t } = useLingui()
  const match = useMatch((state) => state.match)
  const [waiting, setWaiting] = useState('')
  useEffect(() => {
    const offAsked = Events.On('lan:match', (event) => useMatch.setState({ match: event.data }))
    const offEnded = Events.On('lan:match-ended', (event) => closeMatch(event.data))
    return () => {
      offAsked()
      offEnded()
    }
  }, [])
  if (match === null) {
    return null
  }
  const { id, name, number } = match
  const isWaiting = waiting === id
  return (
    <ConfirmationDialog
      open={true}
      title={t`Pair with ${{ name }}?`}
      body={
        isWaiting
          ? t`Waiting for the other computer…`
          : t`Pair only if the other computer shows the same number. Paired computers can send each other mod files.`
      }
      confirmLabel={t`Numbers match`}
      confirmDisabled={isWaiting}
      onConfirm={() => {
        setWaiting(id)
        ApprovePair(id)
          .then(() => useToasts.getState().push({ kind: 'success', title: t`Computer paired` }))
          .catch((error: unknown) => {
            // Cancelling here ends the wait too, and needs no error.
            if (!cancelled.delete(id)) {
              toastError(t`Could not pair`, error)
            }
          })
          .finally(() => closeMatch(id))
      }}
      onCancel={() => {
        if (isWaiting) {
          cancelled.add(id)
        }
        closeMatch(id)
        DeclinePair(id).catch(reportUnexpected)
      }}
    >
      <Typography variant="h4" sx={{ fontFamily: MONO, textAlign: 'center', py: space.pad }}>
        {number}
      </Typography>
    </ConfirmationDialog>
  )
}

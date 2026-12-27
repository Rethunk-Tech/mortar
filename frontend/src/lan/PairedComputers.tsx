import { useLingui } from '@lingui/react/macro'
import { Button } from '@mui/material'
import { sameValue } from '@rethunk/react-load-hooks'
import { Events } from '@wailsio/runtime'
import { useCallback, useEffect, useState } from 'react'
import type { PairedPeer } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/lan/models.ts'
import {
  Paired,
  Unpair,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/lan/service.ts'
import { SettingRow } from '../settings/SettingsSection.tsx'
import { ConfirmationDialog } from '../shell/dialog/ConfirmationDialog.tsx'
import { reportUnexpected, toastError } from '../toasts/report.ts'
import { PairDialog } from './PairDialog.tsx'

export function PairedComputers() {
  const { t } = useLingui()
  const [paired, setPaired] = useState<PairedPeer[]>([])
  const [dialog, setDialog] = useState(false)
  const [unpairing, setUnpairing] = useState<PairedPeer | null>(null)
  const close = useCallback(() => setDialog(false), [])
  const refresh = useCallback(() => {
    Paired()
      .then((next) => setPaired((prev) => (sameValue(prev, next ?? []) ? prev : (next ?? []))))
      .catch(reportUnexpected)
  }, [])
  useEffect(
    () =>
      Events.On('lan:paired', () => {
        refresh()
        setDialog(false)
      }),
    [refresh],
  )
  // Reads the list on mount and again when a dialog closes.
  useEffect(() => {
    if (!dialog) {
      refresh()
    }
  }, [dialog, refresh])
  return (
    <>
      <SettingRow
        label={t`Paired computers`}
        description={t`Profiles you send between paired computers carry their mod files, whatever the source.`}
      >
        <Button onClick={() => setDialog(true)}>{t`Pair a computer`}</Button>
      </SettingRow>
      {paired.map((peer) => (
        <SettingRow key={peer.id} label={peer.name}>
          <Button color="error" onClick={() => setUnpairing(peer)}>
            {t`Unpair`}
          </Button>
        </SettingRow>
      ))}
      <ConfirmationDialog
        open={unpairing !== null}
        tone="danger"
        title={t`Unpair ${{ name: unpairing?.name ?? '' }}?`}
        body={t`Profiles sent between you will no longer carry mod files directly. Pairing again needs a new code.`}
        confirmLabel={t`Unpair`}
        onCancel={() => setUnpairing(null)}
        onConfirm={() => {
          const id = unpairing?.id
          setUnpairing(null)
          if (id) {
            Unpair(id)
              .then(refresh)
              .catch((error: unknown) => toastError(t`Could not unpair`, error))
          }
        }}
      />
      <PairDialog open={dialog} onClose={close} />
    </>
  )
}

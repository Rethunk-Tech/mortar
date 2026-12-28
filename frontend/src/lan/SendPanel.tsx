import { useLingui } from '@lingui/react/macro'
import { Box, Button, CircularProgress, TextField, Typography } from '@mui/material'
import { Events } from '@wailsio/runtime'
import { Inbox, Monitor } from 'lucide-react'
import { useEffect, useState } from 'react'
import type { Peer } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/lan/models.ts'
import {
  PairedTo,
  Send,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/lan/service.ts'
import { buildProfileProjects } from '../develop/builds.ts'
import { modsLabel } from '../i18n/counts.ts'
import { listNames } from '../i18n/list.ts'
import { getProfile } from '../profiles/store.ts'
import { useSettings } from '../settings/store.ts'
import { ShareItem, SharePage, ShareRows } from '../share/ShareRow.tsx'
import { type ShareInclude, toShareInclude } from '../share/shareDefaults.ts'
import { DialogFooter } from '../shell/dialog/AppDialog.tsx'
import { EmptyState } from '../shell/EmptyState.tsx'
import { space } from '../theme/density.ts'
import { errorKind } from '../toasts/errorKind.ts'
import { toastError } from '../toasts/report.ts'
import { useToasts } from '../toasts/store.ts'
import { askPair } from './match.ts'
import { PairDialog } from './PairDialog.tsx'
import { peerSecondary } from './peerSecondary.ts'
import { usePeerLook } from './usePeerLook.ts'

const ICON = 24

// One empty list, so a computer with no saved addresses selects the same array each time.
const NO_ADDRESSES: string[] = []

type OnSent = (to: { name: string; paired: boolean }) => void

type SendTarget = {
  id: string
  name: string
  paired?: boolean
}

function AddressForm({
  disabled,
  onSend,
}: {
  disabled: boolean
  onSend: (address: string) => void
}) {
  const { t } = useLingui()
  const [address, setAddress] = useState('')
  return (
    <Box
      component="form"
      sx={{ display: 'flex', gap: space.gap }}
      onSubmit={(event) => {
        event.preventDefault()
        onSend(address.trim())
      }}
    >
      <TextField
        autoFocus={true}
        fullWidth={true}
        size="small"
        label={t`Host:port`}
        value={address}
        onChange={(event) => setAddress(event.target.value)}
      />
      <Button type="submit" variant="contained" disabled={disabled || address.trim() === ''}>
        {t`Send`}
      </Button>
    </Box>
  )
}

function useSend(game: string, profileId: string, include: ShareInclude, onSent: OnSent) {
  const { t } = useLingui()
  const [sending, setSending] = useState<string | null>(null)
  const send = (target: SendTarget) => {
    const profileName = getProfile(profileId)?.name ?? ''
    setSending(target.id)
    // A typed address says nothing about pairing, so the backend is asked.
    const asked = target.paired === undefined ? PairedTo(target.id) : Promise.resolve(target.paired)
    asked
      .then(async (paired) => {
        // A paired computer gets the development mods' files, so they go out built.
        const failed = paired ? await buildProfileProjects(game, profileId) : null
        if (failed !== null) {
          useToasts.getState().push({
            kind: 'error',
            title: t`${{ name: failed }} did not build`,
            body: t`Nothing was sent. Fix the errors on its card and try again.`,
          })
          return
        }
        const left = (await Send(target.id, game, profileId, toShareInclude(include))) ?? []
        useToasts.getState().push({
          kind: left.length > 0 ? 'warning' : 'success',
          ...(left.length > 0
            ? {
                body: t`Settings files left out (too large or an unusual name): ${{ names: listNames(left, left.length) }}`,
              }
            : {}),
          title: paired
            ? t`Sent ${{ profile: profileName }} to ${{ name: target.name }}; they will copy the files from you`
            : t`Sent to ${{ name: target.name }}`,
        })
        onSent({ name: target.name, paired })
      })
      .catch((error: unknown) => {
        // Busy here is the other Mortar turning away a second share that came within seconds of the last.
        if (errorKind(error) === 'busy') {
          useToasts.getState().push({
            kind: 'error',
            title: t`${{ name: target.name }} is still taking your last share`,
            body: t`Try again in a few seconds.`,
            action: { label: t`Retry`, run: () => send(target) },
          })
          return
        }
        toastError(t`Could not send to ${{ name: target.name }}`, error)
      })
      .finally(() => setSending(null))
  }
  return { sending, send }
}

// The computers a profile can go to, with pairing and sending to an address, as a page of the Share dialog.
export function SendPanel({
  game,
  profileId,
  include,
  mods,
  pairedMods,
  onSent,
}: {
  game: string
  profileId: string
  include: ShareInclude
  // How many mods a computer gets as links, and how many a paired one gets as files.
  mods: number
  pairedMods: number
  onSent: OnSent
}) {
  const { t } = useLingui()
  const { peers, looked, look } = usePeerLook()
  const { sending, send } = useSend(game, profileId, include, onSent)
  const [typing, setTyping] = useState(false)
  const [pairing, setPairing] = useState(false)
  const addresses = useSettings((state) => state.lanAddresses ?? NO_ADDRESSES)
  const busy = sending !== null

  useEffect(
    () =>
      Events.On('lan:paired', () => {
        setPairing(false)
        look()
      }),
    [look],
  )

  const pairWith = (peer: Peer) => {
    askPair(peer.id).catch((error: unknown) => {
      // An older Mortar pairs only by code.
      if (errorKind(error) === 'outdated') {
        setPairing(true)
      } else {
        toastError(t`Could not pair`, error)
      }
    })
  }
  const names = peers.map((peer) => peer.name)
  const whole = [t`Paired`, t`gets ${{ mods: modsLabel(pairedMods) }}`].join(' · ')
  const links = [t`Not paired`, t`gets ${{ mods: modsLabel(mods) }} as links`].join(' · ')
  const sendButton = (target: SendTarget) => (
    <Button
      variant={target.paired ? 'contained' : 'outlined'}
      color={target.paired ? 'primary' : 'inherit'}
      disabled={busy || (!target.paired && mods === 0)}
      startIcon={sending === target.id ? <CircularProgress size={16} /> : undefined}
      onClick={() => send(target)}
      sx={{ flexShrink: 0 }}
    >
      {target.paired ? t`Send` : t`Send links`}
    </Button>
  )
  const toAddress = (address: string) => send({ id: address, name: address })
  return (
    <SharePage
      footer={
        <DialogFooter
          aside={
            <Typography component="span" sx={{ fontSize: 'medium.fontSize' }}>
              {t`Looking for computers…`}
            </Typography>
          }
        >
          <Button variant="outlined" color="inherit" onClick={() => setTyping(!typing)}>
            {t`Use an address…`}
          </Button>
        </DialogFooter>
      }
    >
      {typing ? <AddressForm disabled={busy} onSend={toAddress} /> : null}
      {looked && peers.length === 0 ? (
        <EmptyState
          compact={true}
          icon={<Inbox size={28} />}
          title={t`No Mortar users found nearby`}
        >{t`Ask another Mortar user to open sharing nearby.`}</EmptyState>
      ) : null}
      {peers.length + addresses.length > 0 ? (
        <ShareRows label={t`Send to a computer`}>
          {peers.map((peer) => (
            <ShareItem
              key={peer.id}
              icon={<Monitor size={ICON} />}
              title={peer.name}
              hint={peerSecondary(
                peer,
                names.filter((name) => name === peer.name).length > 1,
                whole,
                links,
              )}
            >
              {sendButton(peer)}
              {peer.paired ? null : (
                <Button
                  variant="outlined"
                  color="inherit"
                  disabled={busy}
                  onClick={() => pairWith(peer)}
                >
                  {t`Pair`}
                </Button>
              )}
            </ShareItem>
          ))}
          {addresses.map((address) => (
            <ShareItem
              key={address}
              icon={<Monitor size={ICON} />}
              title={address}
              hint={t`Recent address`}
            >
              <Button
                variant="outlined"
                color="inherit"
                disabled={busy}
                onClick={() => toAddress(address)}
              >
                {t`Send`}
              </Button>
            </ShareItem>
          ))}
        </ShareRows>
      ) : null}
      <PairDialog open={pairing} onClose={() => setPairing(false)} start="code" />
    </SharePage>
  )
}

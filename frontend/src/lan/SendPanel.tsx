import { useLingui } from '@lingui/react/macro'
import { Box, Button, CircularProgress, TextField, Typography } from '@mui/material'
import { Events } from '@wailsio/runtime'
import { Inbox, Monitor } from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import type { Peer } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/lan/models.ts'
import { Peers, Send } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/lan/service.ts'
import { buildProfileProjects } from '../develop/builds.ts'
import { modsLabel } from '../i18n/counts.ts'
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
import { ShowCodeDialog } from './PairedComputers.tsx'
import { peerSecondary } from './peerSecondary.ts'

const ICON = 24

// Under the service's 6 s peer lifetime, so a computer that leaves drops off within one look, and well inside its 30 s
// browse interest, which each look renews.
const refreshInterval = 5000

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
    // A paired computer gets the development mods' files, so they go out built.
    const built = target.paired ? buildProfileProjects(game, profileId) : Promise.resolve(null)
    built
      .then(async (failed) => {
        if (failed !== null) {
          useToasts.getState().push({
            kind: 'error',
            title: t`${{ name: failed }} did not build`,
            body: t`Nothing was sent. Fix the errors on its card and try again.`,
          })
          return
        }
        await Send(target.id, game, profileId, toShareInclude(include))
        useToasts.getState().push({
          kind: 'success',
          title: target.paired
            ? t`Sent ${{ profile: profileName }} to ${{ name: target.name }}; they will copy the files from you`
            : t`Sent to ${{ name: target.name }}`,
        })
        onSent({ name: target.name, paired: target.paired === true })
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

// The computers sharing nearby: one look now, then another on a timer.
function usePeerLook() {
  const { t } = useLingui()
  const [peers, setPeers] = useState<Peer[]>([])
  const [looked, setLooked] = useState(false)
  const lookedOnce = useRef<boolean>(false)
  const lastPeers = useRef('[]')
  const look = useCallback(() => {
    Peers()
      .then((next) => {
        // An unchanged answer sets nothing: even an updater that keeps the old list commits a render.
        const seen = JSON.stringify(next ?? [])
        if (seen !== lastPeers.current) {
          lastPeers.current = seen
          setPeers(next ?? [])
        }
      })
      .catch((error: unknown) => {
        toastError(t`Could not find Mortar users`, error)
      })
      .finally(() => {
        // Set once: a repeated set still commits a render that changes nothing.
        if (!lookedOnce.current) {
          lookedOnce.current = true
          setLooked(true)
        }
      })
  }, [t])
  useEffect(() => {
    look()
    const timer = globalThis.setInterval(look, refreshInterval)
    return () => globalThis.clearInterval(timer)
  }, [look])
  return { peers, looked, look }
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
      <ShowCodeDialog open={pairing} onClose={() => setPairing(false)} />
    </SharePage>
  )
}

import { useLingui } from '@lingui/react/macro'
import {
  Box,
  Button,
  CircularProgress,
  List,
  ListItem,
  ListItemButton,
  ListItemText,
  Stack,
  TextField,
  Typography,
} from '@mui/material'
import { Events } from '@wailsio/runtime'
import { Inbox, RefreshCw } from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import type { Peer } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/lan/models.ts'
import { Peers, Send } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/lan/service.ts'
import { sourceLabel } from '../brand/sources/sourceLabel.ts'
import { buildProfileProjects } from '../develop/builds.ts'
import { lowerFirst } from '../i18n/lowerFirst.ts'
import { getProfile } from '../profiles/store.ts'
import { useSettings } from '../settings/store.ts'
import { includeAvailability } from '../share/methods.ts'
import { type ShareInclude, toShareInclude } from '../share/shareDefaults.ts'
import { EmptyState } from '../shell/EmptyState.tsx'
import { TipIconButton } from '../shell/TipIconButton.tsx'
import { space } from '../theme/density.ts'
import { errorKind } from '../toasts/errorKind.ts'
import { toastError } from '../toasts/report.ts'
import { useToasts } from '../toasts/store.ts'
import { askPair } from './match.ts'
import { ShowCodeDialog } from './PairedComputers.tsx'
import { peerSecondary } from './peerSecondary.ts'

// Under the service's 6 s peer lifetime, so a computer that leaves drops off within one look, and well inside its 30 s
// browse interest, which each look renews.
const refreshInterval = 5000

// One empty list, so a computer with no saved addresses selects the same array each time.
const NO_ADDRESSES: string[] = []

function sendPeerView(
  looked: boolean,
  refreshing: boolean,
  peerCount: number,
): 'empty' | 'looking' | 'list' {
  if (peerCount === 0 && looked && !refreshing) {
    return 'empty'
  }
  if (peerCount === 0 && !looked) {
    return 'looking'
  }
  return 'list'
}

type SendTarget = {
  id: string
  name: string
  paired?: boolean
}

// Room the row's text leaves for the Pair button, which sits over the row's right edge.
const PAIR_RESERVE = 10

type PeerRowProps = {
  peer: Peer
  sharedName: boolean
  disabled: boolean
  sending: boolean
  onSend: () => void
  onPair: () => void
}

function PeerRow({ peer, sharedName, disabled, sending, onSend, onPair }: PeerRowProps) {
  const { t } = useLingui()
  return (
    <ListItem
      disablePadding={true}
      secondaryAction={
        peer.paired ? undefined : (
          <Button size="small" variant="text" onClick={onPair}>
            {t`Pair`}
          </Button>
        )
      }
    >
      <ListItemButton
        disabled={disabled}
        onClick={onSend}
        sx={peer.paired ? undefined : { pr: PAIR_RESERVE }}
      >
        <ListItemText
          primary={peer.name}
          secondary={peerSecondary(
            peer,
            sharedName,
            [t`Paired`, lowerFirst(t`Whole files`)].join(' · '),
            [t`Not paired`, lowerFirst(t`Only links`)].join(' · '),
          )}
        />
        {sending ? <CircularProgress size={18} /> : null}
      </ListItemButton>
    </ListItem>
  )
}

function LinksOnlyView({
  name,
  include,
  busy,
  onBack,
  onPair,
  onSend,
}: {
  name: string
  include: ShareInclude
  busy: boolean
  onBack: () => void
  onPair: () => void
  onSend: () => void
}) {
  const { t } = useLingui()
  const heldBack = includeAvailability('unpaired').configFiles !== null && include.configFiles
  return (
    <>
      <Typography sx={{ fontWeight: 600 }}>{t`Send only links to ${name}?`}</Typography>
      <Box>
        <Stack spacing={1.5}>
          <Typography variant="body2">
            {t`${name} is not paired with this computer, so Mortar sends the list of mods, not their files. ${name} will download each mod from its site, one click per mod on a free ${{ source: sourceLabel('nexus') }} account.`}
          </Typography>
          {heldBack ? (
            <Typography variant="body2">
              {t`Config files stay here: only a paired computer gets them. Everything else you ticked is sent.`}
            </Typography>
          ) : null}
          <Typography variant="body2">
            {t`Pair the two computers to send whole files instead. Pairing takes a one-time code shown here and typed on ${name}.`}
          </Typography>
        </Stack>
      </Box>
      <Box sx={{ display: 'flex', justifyContent: 'flex-end', gap: space.gap }}>
        <Button onClick={onBack}>{t`Back`}</Button>
        <Button variant="outlined" onClick={onPair}>{t`Pair`}</Button>
        <Button variant="contained" disabled={busy} onClick={onSend}>
          {t`Send links only`}
        </Button>
      </Box>
    </>
  )
}

function AddressRows({
  addresses,
  disabled,
  onPick,
  onSend,
}: {
  addresses: string[]
  disabled: boolean
  onPick: () => void
  onSend: (address: string) => void
}) {
  const { t } = useLingui()
  return (
    <>
      <ListItem disablePadding={true}>
        <ListItemButton disabled={disabled} onClick={onPick}>
          <ListItemText primary={t`Send to an address…`} />
        </ListItemButton>
      </ListItem>
      {addresses.map((address) => (
        <ListItem key={address} disablePadding={true}>
          <ListItemButton disabled={disabled} onClick={() => onSend(address)}>
            <ListItemText primary={address} secondary={t`Recent address`} />
          </ListItemButton>
        </ListItem>
      ))}
    </>
  )
}

function useSend(game: string, profileId: string, include: ShareInclude, onSent: () => void) {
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
        onSent()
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

// The computers sharing nearby: one look now with the spinner, then a quiet look on a timer.
function usePeerLook() {
  const { t } = useLingui()
  const [peers, setPeers] = useState<Peer[]>([])
  const [refreshing, setRefreshing] = useState(false)
  const [looked, setLooked] = useState(false)
  const lookedOnce = useRef<boolean>(false)
  const lastPeers = useRef('[]')
  // A look the reader asked for shows the spinner; the timer's quiet looks change nothing unless the peers did.
  const look = useCallback(
    (shown: boolean) => {
      if (shown) {
        setRefreshing(true)
      }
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
          if (shown) {
            setRefreshing(false)
          }
          // Set once: a repeated set still commits a render that changes nothing.
          if (!lookedOnce.current) {
            lookedOnce.current = true
            setLooked(true)
          }
        })
    },
    [t],
  )
  const refresh = useCallback(() => look(true), [look])

  useEffect(() => {
    look(true)
    const timer = globalThis.setInterval(() => look(false), refreshInterval)
    return () => globalThis.clearInterval(timer)
  }, [look])
  return { peers, refreshing, looked, refresh }
}

// Peer list, links-only confirmation, pairing and send-to-an-address for one profile, shown inside the Share dialog.
export function SendPanel({
  game,
  profileId,
  include,
  onSent,
}: {
  game: string
  profileId: string
  include: ShareInclude
  onSent: () => void
}) {
  const { t } = useLingui()
  const { peers, refreshing, looked, refresh } = usePeerLook()
  const { sending, send } = useSend(game, profileId, include, onSent)
  const [manual, setManual] = useState('')
  const [addressPicker, setAddressPicker] = useState(false)
  const [pairing, setPairing] = useState(false)
  const [linksOnly, setLinksOnly] = useState<Peer | null>(null)
  const addresses = useSettings((state) => state.lanAddresses ?? NO_ADDRESSES)
  // The list gets a send that stays the same and calls the latest, so a refresh spinning leaves the list alone.
  const latestSend = useRef(send)
  latestSend.current = send
  const sendTo = useCallback((target: SendTarget) => latestSend.current(target), [])

  useEffect(
    () =>
      Events.On('lan:paired', () => {
        setPairing(false)
        setLinksOnly(null)
        refresh()
      }),
    [refresh],
  )

  const pairWith = useCallback(
    (peer: Peer) => {
      askPair(peer.id).catch((error: unknown) => {
        // An older Mortar pairs only by code.
        if (errorKind(error) === 'outdated') {
          setPairing(true)
        } else {
          toastError(t`Could not pair`, error)
        }
      })
    },
    [t],
  )

  const view = sendPeerView(looked, refreshing, peers.length)
  const list = useMemo(() => {
    const sharedNames = new Set(
      peers.map((peer) => peer.name).filter((name, index, all) => all.indexOf(name) !== index),
    )
    return (
      <Box>
        {view === 'empty' ? (
          <EmptyState
            compact={true}
            icon={<Inbox size={28} />}
            title={t`No Mortar users found nearby`}
          >{t`Ask another Mortar user to open sharing nearby.`}</EmptyState>
        ) : (
          <List disablePadding={true}>
            {view === 'looking' ? (
              <ListItem>
                <ListItemText primary={t`Looking for Mortar users…`} />
              </ListItem>
            ) : null}
            {peers.map((peer) => (
              <PeerRow
                key={peer.id}
                peer={peer}
                sharedName={sharedNames.has(peer.name)}
                disabled={sending !== null}
                sending={sending === peer.id}
                onSend={() => (peer.paired ? sendTo(peer) : setLinksOnly(peer))}
                onPair={() => pairWith(peer)}
              />
            ))}
            <AddressRows
              addresses={addresses}
              disabled={sending !== null}
              onPick={() => setAddressPicker((current) => !current)}
              onSend={(address) => sendTo({ id: address, name: address })}
            />
          </List>
        )}
        {addressPicker ? (
          <Box sx={{ display: 'flex', gap: space.gap, mt: space.gap }}>
            <TextField
              autoFocus={true}
              fullWidth={true}
              size="small"
              label={t`Host:port`}
              value={manual}
              onChange={(event) => setManual(event.target.value)}
            />
            <Button
              variant="contained"
              disabled={sending !== null || manual.trim() === ''}
              onClick={() => sendTo({ id: manual.trim(), name: manual.trim() })}
            >
              {t`Send`}
            </Button>
          </Box>
        ) : null}
      </Box>
    )
  }, [view, peers, sending, addresses, addressPicker, manual, sendTo, pairWith, t])
  const pairDialog = useMemo(
    () => <ShowCodeDialog open={pairing} onClose={() => setPairing(false)} />,
    [pairing],
  )

  return (
    <Box sx={{ display: 'flex', flexDirection: 'column', gap: space.gap }}>
      {linksOnly ? (
        <LinksOnlyView
          name={linksOnly.name}
          include={include}
          busy={sending !== null}
          onBack={() => setLinksOnly(null)}
          onPair={() => pairWith(linksOnly)}
          onSend={() => {
            const target = linksOnly
            setLinksOnly(null)
            send(target)
          }}
        />
      ) : (
        <>
          <Box sx={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
            <Typography sx={{ fontWeight: 600 }}>{t`Send to`}</Typography>
            <TipIconButton label={t`Refresh`} onClick={refresh} disabled={refreshing}>
              {refreshing ? <CircularProgress size={18} /> : <RefreshCw size={18} />}
            </TipIconButton>
          </Box>
          {list}
        </>
      )}
      {pairDialog}
    </Box>
  )
}

import { useLingui } from '@lingui/react/macro'
import { Box, Button, Typography } from '@mui/material'
import { Inbox, Monitor } from 'lucide-react'
import { type ReactNode, useEffect, useEffectEvent, useState } from 'react'
import {
  Pair,
  PairCode,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/lan/service.ts'
import { ShareItem, ShareRows } from '../share/ShareRow.tsx'
import { AppDialog, DialogFooter } from '../shell/dialog/AppDialog.tsx'
import { TextInput } from '../shell/dialog/FormDialog.tsx'
import { EmptyState } from '../shell/EmptyState.tsx'
import { MONO } from '../theme/theme.ts'
import { errorKind } from '../toasts/errorKind.ts'
import { toastError } from '../toasts/report.ts'
import { useToasts } from '../toasts/store.ts'
import { askPair } from './match.ts'
import { peerSecondary } from './peerSecondary.ts'
import { usePeerLook } from './usePeerLook.ts'

type Page = 'nearby' | 'code' | 'address'
type PageProps = { busy: boolean; onPair: (address: string, code: string) => void }

function NearbyList({ busy, onPair }: PageProps) {
  const { t } = useLingui()
  const { peers, looked } = usePeerLook()
  if (peers.length === 0) {
    return looked ? (
      <EmptyState
        compact={true}
        icon={<Inbox size={28} />}
        title={t`No Mortar computers found nearby.`}
      >
        {t`Open Mortar on the other computer and enable sharing on the local network there.`}
      </EmptyState>
    ) : (
      <Typography color="text.secondary">{t`Looking for computers…`}</Typography>
    )
  }
  return (
    <ShareRows label={t`Computers nearby`}>
      {peers.map((peer) => (
        <ShareItem
          key={peer.id}
          icon={<Monitor size={24} />}
          title={peer.name}
          hint={peerSecondary(
            peer,
            peers.filter((other) => other.name === peer.name).length > 1,
            t`Paired`,
            t`Not paired`,
          )}
        >
          {peer.paired ? null : (
            <Button
              variant="outlined"
              color="inherit"
              disabled={busy}
              onClick={() => onPair(peer.id, '')}
            >
              {t`Pair`}
            </Button>
          )}
        </ShareItem>
      ))}
    </ShareRows>
  )
}

function PairForm({
  ready,
  children,
  onSubmit,
}: {
  ready: boolean
  children: ReactNode
  onSubmit: () => void
}) {
  const { t } = useLingui()
  return (
    <Box
      component="form"
      sx={{ display: 'flex', flexDirection: 'column', gap: 2 }}
      onSubmit={(event) => {
        event.preventDefault()
        if (ready) {
          onSubmit()
        }
      }}
    >
      {children}
      <Button type="submit" variant="contained" disabled={!ready} sx={{ alignSelf: 'flex-end' }}>
        {t`Pair`}
      </Button>
    </Box>
  )
}

/** This computer's own code to type on the other one, or the other way round. */
function CodePage({ busy, onPair, onFail }: PageProps & { onFail: () => void }) {
  const { t } = useLingui()
  const [own, setOwn] = useState('')
  const [code, setCode] = useState('')
  const fail = useEffectEvent((error: unknown) => {
    toastError(t`Could not start pairing`, error)
    onFail()
  })
  // Once per visit: each request replaces the code someone may be typing on the other computer.
  useEffect(() => {
    let live = true
    PairCode()
      .then((next) => live && setOwn(next))
      .catch((error: unknown) => live && fail(error))
    return () => {
      live = false
    }
  }, [])
  return (
    <Box sx={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
      <Box sx={{ textAlign: 'center' }}>
        <Typography color="text.secondary">{t`Type this on the other computer`}</Typography>
        <Typography variant="h4" sx={{ fontFamily: MONO, py: 1.5 }}>
          {own || '…'}
        </Typography>
        <Typography sx={{ fontSize: 'small.fontSize', color: 'text.secondary' }}>
          {t`It works once, for five minutes.`}
        </Typography>
      </Box>
      <Box sx={{ borderTop: 1, borderColor: 'divider', pt: 3 }}>
        <PairForm ready={!busy && code.trim() !== ''} onSubmit={() => onPair('', code.trim())}>
          <TextInput label={t`Or type the code it shows`} value={code} onChange={setCode} />
        </PairForm>
      </Box>
    </Box>
  )
}

function AddressPage({ busy, onPair }: PageProps) {
  const { t } = useLingui()
  const [address, setAddress] = useState('')
  const [code, setCode] = useState('')
  return (
    <PairForm
      ready={!busy && address.trim() !== ''}
      onSubmit={() => onPair(address.trim(), code.trim())}
    >
      <TextInput autoFocus={true} label={t`Host:port`} value={address} onChange={setAddress} />
      <TextInput
        label={t`Code (optional)`}
        value={code}
        onChange={setCode}
        hint={t`Leave it empty to compare a number on both screens instead.`}
      />
    </PairForm>
  )
}

/** Pairs this computer with another by any one way: picking it, a code either one shows, or its address. */
export function PairDialog({
  open,
  onClose,
  start = 'nearby',
}: {
  open: boolean
  onClose: () => void
  start?: Page
}) {
  const { t } = useLingui()
  const [page, setPage] = useState<Page>(start)
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    if (open) {
      setPage(start)
    }
  }, [open, start])
  const pair = (address: string, code: string) => {
    setBusy(true)
    const asked =
      code === ''
        ? askPair(address)
        : Pair(address, code).then(() => {
            useToasts.getState().push({ kind: 'success', title: t`Computer paired` })
          })
    asked
      .then(onClose)
      .catch((error: unknown) => {
        const needsCode = code === '' && errorKind(error) === 'outdated'
        toastError(
          needsCode
            ? t`That computer has an older Mortar, so pairing with it needs its code`
            : t`Could not pair`,
          error,
        )
        // The address page has its own code field, so what was typed there stays.
        if (needsCode && page === 'nearby') {
          setPage('code')
        }
      })
      .finally(() => setBusy(false))
  }
  const views = {
    nearby: {
      title: t`Pair a computer`,
      body: <NearbyList busy={busy} onPair={pair} />,
      aside: t`Not in the list?`,
      next: { label: t`Use a code…`, page: 'code' as const },
      back: undefined,
    },
    code: {
      title: t`Use a code`,
      body: <CodePage busy={busy} onPair={pair} onFail={onClose} />,
      aside: t`On another network?`,
      next: { label: t`Use an address…`, page: 'address' as const },
      back: 'nearby' as const,
    },
    address: {
      title: t`Use an address`,
      body: <AddressPage busy={busy} onPair={pair} />,
      aside: '',
      next: undefined,
      back: 'code' as const,
    },
  }
  const { title, body, aside, next, back } = views[page]
  return (
    <AppDialog
      open={open}
      onClose={onClose}
      title={title}
      closeButton={true}
      onBack={back && page !== start ? () => setPage(back) : undefined}
      footer={
        next ? (
          <DialogFooter aside={aside}>
            <Button variant="outlined" color="inherit" onClick={() => setPage(next.page)}>
              {next.label}
            </Button>
          </DialogFooter>
        ) : null
      }
    >
      {body}
    </AppDialog>
  )
}

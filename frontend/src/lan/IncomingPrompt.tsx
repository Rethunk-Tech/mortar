import { plural } from '@lingui/core/macro'
import { useLingui } from '@lingui/react/macro'
import {
  Box,
  Button,
  CircularProgress,
  List,
  ListItem,
  ListItemButton,
  ListItemText,
  Typography,
} from '@mui/material'
import { useEffect, useRef, useState } from 'react'
import type {
  Arrival,
  TransferProgress,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/lan/models.ts'
import {
  CancelTransfer,
  Hold,
  Pending,
  Transfer,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/lan/service.ts'
import type { Result } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/sharesvc/models.ts'
import { useGameInfo } from '../games/info.ts'
import { formatBytes } from '../i18n/bytes.ts'
import { isGameId, useNav } from '../nav/store.ts'
import { useProfiles } from '../profiles/store.ts'
import { useSettings } from '../settings/store.ts'
import { openImport, useImportDialog } from '../share/store.ts'
import { DisabledReason } from '../shell/DisabledReason.tsx'
import { AppDialog, DialogFooter } from '../shell/dialog/AppDialog.tsx'
import { ErrorRetry } from '../shell/ErrorRetry.tsx'
import { space } from '../theme/density.ts'
import { type InlineError, inlineError, reportUnexpected, toastError } from '../toasts/report.ts'
import { usePending } from '../toasts/usePending.ts'
import { useIncomingShares } from './incoming.ts'
import { reconcile, reopen } from './reconcile.ts'
import { choose, lanOriginOf, mappedProfile } from './resume.ts'

// A share imports into its own game and compares against that game's profiles, whatever game is open when it arrives.
async function openGameOf(game: string) {
  if (!isGameId(game)) {
    return
  }
  if (useProfiles.getState().game?.id !== game) {
    await useProfiles.getState().load(game)
  }
  useNav.getState().openGame(game)
}

// The sender's profile, for remembering where this share lands.
function lanOf(arrival: Arrival) {
  const lan = lanOriginOf(arrival)
  return lan ? { lan } : {}
}

// Drops the imported share; a paired one, which carried files and has a sender to answer, is then checked.
function imported(arrival: Arrival, remove: (id: number) => void) {
  return (result: Result) => {
    remove(arrival.id)
    if (arrival.paired) {
      reconcile(arrival, result, () => reopen(arrival, result.profile.id, lanOf(arrival)))
    }
  }
}

function CopyingDialog({
  open,
  progress,
  onCancel,
}: {
  open: boolean
  progress: TransferProgress | undefined
  onCancel: () => void
}) {
  const { t } = useLingui()
  return (
    <AppDialog
      open={open}
      onClose={() => undefined}
      closable={false}
      size="sm"
      title={t`Copying mod files`}
      footer={
        <DialogFooter>
          <Button onClick={onCancel}>{t`Cancel`}</Button>
        </DialogFooter>
      }
    >
      <Box sx={{ display: 'flex', alignItems: 'center', gap: space.pad }}>
        <CircularProgress size={24} />
        <Typography>
          {progress
            ? [
                plural(
                  { count: progress.total },
                  {
                    one: `${{ current: progress.current }} of # mod`,
                    other: `${{ current: progress.current }} of # mods`,
                  },
                ),
                formatBytes(progress.bytes),
                t`${{ rate: formatBytes(progress.rate) }}/s`,
              ].join(' · ')
            : t`Preparing transfer…`}
        </Typography>
      </Box>
    </AppDialog>
  )
}

function ChooseDialog({
  open,
  profiles,
  onPick,
  onClose,
}: {
  open: boolean
  profiles: { id: string; name: string }[]
  onPick: (profileId: string) => void
  onClose: () => void
}) {
  const { t } = useLingui()
  return (
    <AppDialog
      open={open}
      onClose={onClose}
      size="sm"
      title={t`Update an existing profile`}
      footer={
        <DialogFooter>
          <Button onClick={onClose}>{t`Cancel`}</Button>
        </DialogFooter>
      }
    >
      <List disablePadding={true}>
        {profiles.map((profile) => (
          <ListItem key={profile.id} disablePadding={true}>
            <ListItemButton onClick={() => onPick(profile.id)}>
              <ListItemText primary={profile.name} />
            </ListItemButton>
          </ListItem>
        ))}
      </List>
    </AppDialog>
  )
}

// The profile an earlier share of the same sender profile went into. The profile list is the open game's, so a
// share for another game cannot be matched until that game is open.
function useResumedProfile(arrival: Arrival | undefined) {
  const profiles = useProfiles((state) => state.profiles)
  const loadedGame = useProfiles((state) => state.game?.id)
  return mappedProfile(
    arrival && loadedGame === arrival.game ? lanOriginOf(arrival) : undefined,
    profiles,
  )
}

type Choice = ReturnType<typeof choose>

function OfferButtons({
  incomingGame,
  sender,
  hasProfiles,
  busy,
  choice,
  onDecline,
  onChoose,
  onAccept,
}: {
  incomingGame: string
  sender: string
  hasProfiles: boolean
  busy: boolean
  choice: Choice
  onDecline: () => void
  onChoose: () => void
  onAccept: (profileId?: string) => void
}) {
  const { t } = useLingui()
  return (
    <>
      <Button onClick={onDecline} disabled={busy}>{t`Decline`}</Button>
      <DisabledReason title={t`Create a profile first.`} disabled={!hasProfiles}>
        <Button
          onClick={() => openGameOf(incomingGame).then(onChoose).catch(reportUnexpected)}
          disabled={!hasProfiles || busy}
        >
          {t`Update an existing profile…`}
        </Button>
      </DisabledReason>
      {choice.kind === 'update' ? (
        <>
          <Button onClick={() => onAccept()} disabled={busy}>
            {t`Import as new profile`}
          </Button>
          <Button variant="contained" onClick={() => onAccept(choice.profileId)} disabled={busy}>
            {t`Update ${{ name: choice.name }} from ${sender}`}
          </Button>
        </>
      ) : (
        <Button variant="contained" onClick={() => onAccept()} disabled={busy}>
          {t`Import as new profile`}
        </Button>
      )}
    </>
  )
}

function useAutoAccept({
  paired,
  autoAccept,
  incomingId,
  removeById,
  cancelledTransfer,
  setChoosing,
  setTransferring,
  setTransferError,
}: {
  paired: boolean
  autoAccept: boolean
  incomingId: number | string
  removeById: (id: number) => void
  cancelledTransfer: { current: boolean }
  setChoosing: (on: boolean) => void
  setTransferring: (on: boolean) => void
  setTransferError: (error: InlineError | null) => void
}) {
  useEffect(() => {
    if (!(paired && autoAccept && incomingId)) {
      return
    }
    const [item] = useIncomingShares.getState().items
    if (item?.id !== incomingId) {
      return
    }
    let cancelled = false
    setChoosing(false)
    setTransferError(null)
    setTransferring(true)
    cancelledTransfer.current = false
    Transfer(incomingId)
      .then(() => openGameOf(item.game))
      .then(() => {
        if (cancelled) {
          return
        }
        setTransferring(false)
        const resumed = mappedProfile(lanOriginOf(item), useProfiles.getState().profiles)
        openImport({
          ...(resumed ? { profileId: resumed.id } : {}),
          data: item.payload,
          ...lanOf(item),
          onImported: imported(item, removeById),
        })
      })
      .catch((error: unknown) => {
        if (cancelled) {
          return
        }
        setTransferring(false)
        if (!cancelledTransfer.current) {
          setTransferError(inlineError(error))
        }
      })
    return () => {
      cancelled = true
    }
  }, [
    autoAccept,
    incomingId,
    removeById,
    cancelledTransfer,
    paired,
    setChoosing,
    setTransferring,
    setTransferError,
  ])
}

// The cause is written out: a tooltip alone hides why the copy failed.
function TransferError({ error, onRetry }: { error: InlineError; onRetry: () => void }) {
  return (
    <>
      <ErrorRetry error={error} onRetry={onRetry} />
      <Typography variant="body2" color="text.secondary" sx={{ wordBreak: 'break-word' }}>
        {error.details}
      </Typography>
    </>
  )
}

function cancelCopy(id: number, failed: string) {
  CancelTransfer(id).catch((error: unknown) => toastError(failed, error))
}

// The share waits behind the import it opened, without expiring, and asks again if that closes without importing.
function useHeldImport(id: number | string) {
  const importing = useImportDialog((s) => s.request !== null || s.waiting !== null)
  useEffect(() => {
    if (!(importing && typeof id === 'number')) {
      return
    }
    Hold(id, true).catch(reportUnexpected)
    return () => {
      Hold(id, false).catch(reportUnexpected)
    }
  }, [importing, id])
  return importing
}

export function IncomingPrompt() {
  const { t } = useLingui()
  const incoming = useIncomingShares((state) => state.items[0])
  const removeById = useIncomingShares((state) => state.removeById)
  const profiles = useProfiles((state) => state.profiles)
  const loadedGame = useProfiles((state) => state.game?.id)
  const incomingGame = incoming?.game ?? ''
  const gameName = useGameInfo(incomingGame)?.name || incomingGame
  const progress = useIncomingShares((state) =>
    incoming ? state.progress[incoming.id] : undefined,
  )
  const [choosing, setChoosing] = useState(false)
  const [transferring, setTransferring] = useState(false)
  const [transferError, setTransferError] = useState<InlineError | null>(null)
  const mapped = useResumedProfile(incoming)
  const autoAccept = useSettings((s) => s.lanAutoAcceptPaired)
  const incomingId = incoming?.id ?? ''
  const paired = incoming?.paired === true
  const importing = useHeldImport(incomingId)

  // The profile the player chose to update, so a retry after a failed transfer updates it too.
  const chosenId = useRef('')
  // A cancelled copy ends the transfer with an error that is the player's own doing, not a failure to retry.
  const cancelledTransfer = useRef(false)
  const [answering, answer] = usePending()
  const accept = async (profileId = '') => {
    if (!incoming) {
      return
    }
    // Accepted or dismissed elsewhere (`mortar lan accept`) since it arrived: importing it again would make a copy.
    if (!((await Pending()) ?? []).some((a) => a.id === incoming.id)) {
      removeById(incoming.id)
      return
    }
    chosenId.current = profileId
    setChoosing(false)
    setTransferError(null)
    if (incoming.paired) {
      setTransferring(true)
      cancelledTransfer.current = false
      try {
        await Transfer(incoming.id)
      } catch (error) {
        setTransferring(false)
        if (!cancelledTransfer.current) {
          setTransferError(inlineError(error))
        }
        return
      }
      setTransferring(false)
    }
    await openGameOf(incoming.game)
    openImport({
      ...(profileId ? { profileId } : {}),
      data: incoming.payload,
      ...lanOf(incoming),
      onImported: imported(incoming, removeById),
    })
  }

  useAutoAccept({
    paired,
    autoAccept,
    incomingId,
    removeById,
    cancelledTransfer,
    setChoosing,
    setTransferring,
    setTransferError,
  })

  if (!incoming) {
    return null
  }
  const decline = () => {
    setChoosing(false)
    removeById(incoming.id)
  }
  const choice = choose(mapped)
  return (
    <>
      <AppDialog
        open={!(choosing || transferring || importing)}
        onClose={() => undefined}
        closable={false}
        size="lg"
        title={
          <span title={incomingGame}>
            {t`${{ sender: incoming.sender }} sent you ${{ profile: incoming.profileName }} (${{ game: gameName }})`}
          </span>
        }
        footer={
          <DialogFooter>
            <OfferButtons
              incomingGame={incomingGame}
              sender={incoming.sender}
              hasProfiles={loadedGame !== incomingGame || profiles.length > 0}
              busy={answering}
              choice={choice}
              onDecline={decline}
              onChoose={() => setChoosing(true)}
              onAccept={(profileId) => answer(() => accept(profileId))}
            />
          </DialogFooter>
        }
      >
        <Typography color="text.secondary">
          {incoming.paired
            ? t`The mod files can be copied directly from this Mortar.`
            : t`The files will download from each mod's source.`}
        </Typography>
        {transferError ? (
          <TransferError
            error={transferError}
            onRetry={() => accept(chosenId.current).catch(reportUnexpected)}
          />
        ) : null}
      </AppDialog>
      <CopyingDialog
        open={transferring}
        progress={progress}
        onCancel={() => {
          cancelledTransfer.current = true
          cancelCopy(incoming.id, t`Could not cancel transfer`)
        }}
      />
      <ChooseDialog
        open={choosing}
        profiles={profiles}
        onPick={(profileId) => answer(() => accept(profileId))}
        onClose={() => setChoosing(false)}
      />
    </>
  )
}

import { useLingui } from '@lingui/react/macro'
import { Box, Button, Typography } from '@mui/material'
import { useLoaded } from '@rethunk/react-load-hooks'
import { Plus } from 'lucide-react'
import { useShallow } from 'zustand/react/shallow'
import type { Profile } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/models.ts'
import { ProfilesWithMod } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/service.ts'
import type {
  Fit,
  Lack,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/savessvc/models.ts'
import { LockedReason } from '../mods/LockedReason.tsx'
import { lockedHint } from '../mods/lockedHint.ts'
import { useLocked } from '../mods/useLocked.ts'
import { shareInFlight } from '../profiles/listProfiles.ts'
import { useProfiles } from '../profiles/store.ts'
import { download, type Want } from '../queue/actions.ts'
import { useQueue } from '../queue/store.ts'
import { pendingFor } from '../queue/totals.ts'
import { nowrap, space } from '../theme/density.ts'
import { reportUnexpected } from '../toasts/report.ts'
import { usePending } from '../toasts/usePending.ts'
import { LackChipActions } from './lackChipActions.tsx'
import { wantFor } from './wantFor.ts'

function LackChip({
  fit,
  lack,
  profile,
  game,
}: {
  fit: Fit
  lack: Lack
  profile: Profile
  game: string
}) {
  const { t } = useLingui()
  const { name } = lack
  const locked = useLocked()
  const { data: source } = useLoaded<{ id: string; name: string } | null>(
    () =>
      withMod(game, lack.id).then((rows) => {
        const row = (rows ?? []).find((candidate) => candidate.profileId !== profile.id)
        const sourceName = useProfiles
          .getState()
          .profiles.find((candidate) => candidate.id === row?.profileId)?.name
        return row && sourceName ? { id: row.profileId, name: sourceName } : null
      }),
    [game, lack.id, profile.id],
    null,
    reportUnexpected,
  )
  const want = lack.disabled ? null : wantFor(lack)
  const queued = useQueue((s) =>
    want ? pendingFor(s.state.items, profile.id, want.modId ?? 0, want.repo ?? '') : false,
  )
  let plusTitle = t`Add to profile`
  if (queued) {
    plusTitle = t`Queued`
  }
  if (locked) {
    plusTitle = t(lockedHint)
  }
  return (
    <Box
      sx={{
        display: 'flex',
        alignItems: 'center',
        gap: 0.25,
        pl: space.gap,
        pr: 0.25,
        borderRadius: '4px',
        bgcolor: 'var(--mortar-overlay-30)',
      }}
    >
      <Typography sx={{ fontSize: 'base.fontSize', ...nowrap }}>
        {lack.disabled ? t`${name} (disabled)` : lack.name}
      </Typography>
      <LackChipActions
        fit={fit}
        lack={lack}
        profile={profile}
        game={game}
        locked={locked}
        queued={queued}
        plusTitle={plusTitle}
        source={source}
      />
    </Box>
  )
}

const withModReads = shareInFlight<Awaited<ReturnType<typeof ProfilesWithMod>>>()

// Chips for one mod across several saves ask once.
const withMod = (game: string, modId: string) =>
  withModReads(`${game}\n${modId}`, () => Promise.resolve(ProfilesWithMod(game, modId)))

export function AddAll({ missing, profile }: { missing: Lack[]; profile: Profile }) {
  const { t } = useLingui()
  const [pending, run] = usePending()
  const locked = useLocked()
  const allWants = missing
    .map((lack) => (lack.disabled ? null : wantFor(lack)))
    .filter((want): want is Want => want !== null)
  const pendingIdx = useQueue(
    useShallow((s) =>
      allWants.flatMap((want, i) =>
        pendingFor(s.state.items, profile.id, want.modId ?? 0, want.repo ?? '') ? [i] : [],
      ),
    ),
  )
  const wants = allWants.filter((_, i) => !pendingIdx.includes(i))
  if (wants.length < 2) {
    return null
  }
  return (
    <LockedReason locked={locked}>
      <Button
        size="small"
        variant="outlined"
        color="inherit"
        startIcon={<Plus size={14} />}
        disabled={pending || locked}
        onClick={() => run(() => download(wants))}
      >
        {t`Add all ${{ count: wants.length }}`}
      </Button>
    </LockedReason>
  )
}

export function MissingChips({ fit, profile, game }: { fit: Fit; profile: Profile; game: string }) {
  const missing = fit.missing ?? []
  if (missing.length === 0) {
    return null
  }
  return (
    <Box sx={{ display: 'flex', alignItems: 'center', gap: 0.75, flexWrap: 'wrap' }}>
      {missing.map((lack) => (
        <LackChip key={lack.id} fit={fit} lack={lack} profile={profile} game={game} />
      ))}
    </Box>
  )
}

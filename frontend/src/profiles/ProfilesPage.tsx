import {
  closestCenter,
  DndContext,
  type DragEndEvent,
  KeyboardSensor,
  PointerSensor,
  type UniqueIdentifier,
  useSensor,
  useSensors,
} from '@dnd-kit/core'
import {
  arrayMove,
  SortableContext,
  sortableKeyboardCoordinates,
  verticalListSortingStrategy,
} from '@dnd-kit/sortable'
import { plural } from '@lingui/core/macro'
import { useLingui } from '@lingui/react/macro'
import { Box, Button, ButtonBase, Typography } from '@mui/material'
import { isTypingTarget } from '@rethunk/dom-input-nav'
import {
  ArrowLeft,
  Download,
  FolderOpen,
  Plus,
  RotateCcw,
  SearchX,
  Trash2,
  Wrench,
} from 'lucide-react'
import { memo, useCallback, useEffect, useRef, useState } from 'react'
import { PickFolder } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/picker/service.ts'
import type {
  Profile,
  TrashItem,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/models.ts'
import {
  ForgetFolder,
  LocateFolder,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/service.ts'
import { compact } from '../game/compact.ts'
import { NewProfileDialog } from '../game/NewProfileDialog.tsx'
import { useProfilePageBadges } from '../game/useSidebarProfiles.ts'
import { SavedGroupsSection } from '../groups/SavedGroupsSection.tsx'
import { localId } from '../mods/dependents.ts'
import { modId } from '../mods/lookup.ts'
import { useCurrentGame } from '../nav/currentGame.ts'
import { useNav } from '../nav/store.ts'
import { dialogOpen } from '../settings/shortcuts.ts'
import { shouldLeavePageOnEscape } from '../settings/shouldLeavePageOnEscape.ts'
import { openImport } from '../share/store.ts'
import { baseName } from '../shell/baseName.ts'
import { ConfirmationDialog } from '../shell/dialog/ConfirmationDialog.tsx'
import { useDragAnnouncements } from '../shell/dragAnnouncements.ts'
import { EmptyState } from '../shell/EmptyState.tsx'
import { SearchField } from '../shell/SearchField.tsx'
import { TipIconButton } from '../shell/TipIconButton.tsx'
import { space } from '../theme/density.ts'
import { errorDetails } from '../toasts/errorKind.ts'
import { reportError, reportUnexpected } from '../toasts/report.ts'
import { usePending } from '../toasts/usePending.ts'
import { findModInProfiles, onFindAllFocus, openModInProfile } from './findMod.ts'
import { ProfileRow } from './ProfileRow.tsx'
import { RecentChanges } from './RecentChanges.tsx'
import { useProfiles } from './store.ts'
import { useBudgets } from './useBudgets.ts'

function TrashRow({ item }: { item: TrashItem }) {
  const { t } = useLingui()
  const restore = useProfiles((s) => s.restore)
  const purge = useProfiles((s) => s.purge)
  const [pending, run] = usePending()
  const [confirming, setConfirming] = useState(false)
  const days = plural({ count: item.daysLeft }, { one: '# day left', other: '# days left' })
  return (
    <Box
      sx={{
        display: 'flex',
        alignItems: 'center',
        gap: 0.5,
        py: space.gap,
        pl: space.pad,
        pr: 0.5,
        bgcolor: 'var(--mortar-raised)',
        borderRadius: '6px',
      }}
    >
      <Box sx={{ flex: 1, minWidth: 0 }}>
        <Typography
          noWrap={true}
          title={item.name}
          sx={{ fontSize: 'lead.fontSize', fontWeight: 600 }}
        >
          {item.name}
        </Typography>
        <Typography sx={{ fontSize: 'base.fontSize', color: 'text.secondary' }}>{days}</Typography>
      </Box>
      <TipIconButton
        label={t`Restore ${{ name: item.name }}`}
        disabled={pending}
        onClick={() => run(() => restore(item.id))}
      >
        <RotateCcw size={16} />
      </TipIconButton>
      <TipIconButton
        label={t`Delete ${{ name: item.name }} permanently`}
        color="error"
        disabled={pending}
        onClick={() => setConfirming(true)}
      >
        <Trash2 size={16} />
      </TipIconButton>
      <ConfirmationDialog
        open={confirming}
        title={t`Delete ${{ name: item.name }} permanently?`}
        body={t`This cannot be undone.`}
        confirmLabel={t`Delete permanently`}
        tone="danger"
        onCancel={() => setConfirming(false)}
        onConfirm={() => {
          setConfirming(false)
          run(() => purge(item.id))
        }}
      />
    </Box>
  )
}

// A profile kept in a folder that is gone: point it at the folder's new place, or drop it (the folder is left alone).
function MissingActions({
  item,
  pending,
  run,
}: {
  item: Profile
  pending: boolean
  run: (work: () => Promise<unknown>) => void
}) {
  const { t } = useLingui()
  const game = useProfiles((s) => s.game?.id ?? '')
  const refresh = useProfiles((s) => s.refresh)
  const locate = () =>
    PickFolder(t`Choose the folder that holds this profile`)
      .then(
        (folder) =>
          folder &&
          run(async () => {
            await LocateFolder(game, item.id, folder)
            await refresh()
          }),
      )
      .catch(reportError(t`Could not open the file dialog`))
  return (
    <>
      <Button size="small" disabled={pending} onClick={locate}>
        {t`Locate folder…`}
      </Button>
      <Button
        size="small"
        color="error"
        disabled={pending}
        onClick={() =>
          run(async () => {
            await ForgetFolder(game, item.id)
            await refresh()
          })
        }
      >
        {t`Forget`}
      </Button>
    </>
  )
}

function DamagedName({ item }: { item: Profile }) {
  const { t } = useLingui()
  const folder = item.folder ?? ''
  const label =
    item.missing && !item.name ? t`Profile in ${folder}` : item.name || baseName(item.id)
  return (
    <Typography noWrap={true} title={label} sx={{ fontSize: 'lead.fontSize', fontWeight: 600 }}>
      {label}
    </Typography>
  )
}

// Memoised, like the page's other parts: profile sizes and badges arriving re-render the rows, not these.
const Damaged = memo(function DamagedView() {
  const { t } = useLingui()
  const damaged = useProfiles((s) => s.damaged)
  const openFolder = useProfiles((s) => s.openFolder)
  const repair = useProfiles((s) => s.repair)
  const remove = useProfiles((s) => s.remove)
  const [pending, run] = usePending()
  if (damaged.length === 0) {
    return null
  }
  return (
    <Box
      component="section"
      aria-label={t`Damaged`}
      sx={{ display: 'flex', flexDirection: 'column', gap: space.gap, mb: 2 }}
    >
      <Typography
        component="h2"
        sx={{ fontSize: 'large.fontSize', fontWeight: 700 }}
      >{t`Damaged`}</Typography>
      {damaged.map((item) => (
        <Box
          key={item.id}
          sx={{
            display: 'flex',
            alignItems: 'center',
            gap: 0.5,
            py: space.gap,
            pl: space.pad,
            pr: 0.5,
            bgcolor: 'var(--mortar-raised)',
            borderRadius: '6px',
          }}
        >
          <Box sx={{ flex: 1, minWidth: 0 }}>
            <DamagedName item={item} />
            <Typography
              sx={{ fontSize: 'base.fontSize', color: 'text.secondary' }}
              title={item.missing ? item.folder : errorDetails(item.error)}
            >
              {item.missing
                ? (item.missingReason ?? t`Its folder is not there`)
                : t`Could not read this profile`}
            </Typography>
          </Box>
          {item.missing ? <MissingActions item={item} pending={pending} run={run} /> : null}
          {item.missing ? null : (
            <>
              <TipIconButton
                label={t`Open folder`}
                disabled={pending}
                onClick={() => run(() => openFolder(item.id))}
              >
                <FolderOpen size={16} />
              </TipIconButton>
              <TipIconButton
                label={item.repairError || t`Repair`}
                disabled={pending || Boolean(item.repairError)}
                onClick={() => run(() => repair(item.id))}
              >
                <Wrench size={16} />
              </TipIconButton>
              <TipIconButton
                label={t`Delete`}
                color="error"
                disabled={pending}
                onClick={() => run(() => remove(item.id))}
              >
                <Trash2 size={16} />
              </TipIconButton>
            </>
          )}
        </Box>
      ))}
    </Box>
  )
})

const Trash = memo(function TrashView() {
  const { t } = useLingui()
  const trash = useProfiles((s) => s.trash)
  const purgeTrash = useProfiles((s) => s.purgeTrash)
  const [confirming, setConfirming] = useState(false)
  const [pending, run] = usePending()
  return (
    <Box
      component="aside"
      aria-label={t`Recently deleted`}
      sx={{
        display: 'flex',
        flexDirection: 'column',
        gap: space.gap,
        p: space.pad,
        bgcolor: 'var(--mortar-panel)',
        borderRadius: '8px',
      }}
    >
      <Box sx={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
        <Typography
          component="h2"
          sx={{ fontSize: 'large.fontSize', fontWeight: 700 }}
        >{t`Recently deleted`}</Typography>
        {trash.length === 0 ? null : (
          <TipIconButton
            label={t`Empty trash`}
            color="error"
            disabled={pending}
            onClick={() => setConfirming(true)}
          >
            <Trash2 size={16} />
          </TipIconButton>
        )}
      </Box>
      <Typography sx={{ fontSize: 'base.fontSize', lineHeight: 1.45 }}>
        {t`Deleted profiles stay here, mods and settings included.`}
      </Typography>
      {trash.map((item) => (
        <TrashRow key={item.id} item={item} />
      ))}
      <ConfirmationDialog
        open={confirming}
        title={t`Empty trash?`}
        body={t`This cannot be undone.`}
        confirmLabel={t`Empty trash`}
        tone="danger"
        onCancel={() => setConfirming(false)}
        onConfirm={() => {
          setConfirming(false)
          run(purgeTrash)
        }}
      />
    </Box>
  )
})

const FindModSearch = memo(function FindModSearchView({ profiles }: { profiles: Profile[] }) {
  const { t } = useLingui()
  const [query, setQuery] = useState('')
  const inputRef = useRef<HTMLInputElement>(null)
  const hits = findModInProfiles(profiles, query)
  useEffect(() => onFindAllFocus(() => inputRef.current?.focus()), [])
  return (
    <Box sx={{ px: space.pad, pt: space.pad, flexShrink: 0 }}>
      <SearchField
        fullWidth={true}
        value={query}
        onChange={setQuery}
        label={t`Find a mod in all profiles`}
        inputRef={inputRef}
      />
      {hits.length === 0 && query.trim() !== '' ? (
        <EmptyState icon={<SearchX />} title={t`No mod matches`} compact={true}>
          {t`No profile holds a mod by that name or id.`}
        </EmptyState>
      ) : null}
      {hits.length > 0 ? (
        <Box sx={{ mt: space.gap, display: 'flex', flexDirection: 'column', gap: 0.25 }}>
          {hits.map((h) => (
            <Button
              key={`${h.profileId}/${modId(h)}`}
              onClick={() => openModInProfile(h)}
              title={`${h.name} · ${localId(h.id)} · ${h.profileName} · ${h.version} · ${h.enabled ? t`Enabled` : t`Disabled`}`}
              sx={{
                minWidth: 0,
                overflow: 'hidden',
                textOverflow: 'ellipsis',
                justifyContent: 'flex-start',
                fontSize: 'base.fontSize',
              }}
            >
              {`${h.name} · ${h.profileName} · ${h.version} · ${h.enabled ? t`Enabled` : t`Disabled`}`}
            </Button>
          ))}
        </Box>
      ) : null}
    </Box>
  )
})

const ProfilesHeader = memo(function ProfilesHeaderView({
  onBack,
  onCreate,
}: {
  onBack: () => void
  // Left out while the list is empty: the empty state offers New profile itself.
  onCreate: (() => void) | undefined
}) {
  const { t } = useLingui()
  return (
    <Box
      sx={{
        display: 'flex',
        alignItems: 'center',
        gap: space.gap,
        height: 64,
        flexShrink: 0,
        px: space.pad,
        bgcolor: 'background.paper',
      }}
    >
      <ButtonBase
        aria-label={t`Back`}
        onClick={onBack}
        sx={{
          width: 44,
          height: 44,
          borderRadius: '6px',
          '&:hover': { bgcolor: 'action.hover' },
        }}
      >
        <ArrowLeft size={20} />
      </ButtonBase>
      <Typography component="h1" sx={{ fontSize: 26, fontWeight: 700, flex: 1 }}>
        {t`Profiles`}
      </Typography>
      <Button
        variant="outlined"
        color="inherit"
        startIcon={<Download size={16} />}
        onClick={() => openImport()}
        sx={{ height: 40, px: space.pad, fontSize: 'medium.fontSize' }}
      >
        {t`Import…`}
      </Button>
      {onCreate ? (
        <Button
          variant="contained"
          startIcon={<Plus size={16} />}
          onClick={onCreate}
          sx={{ height: 40, px: space.pad, fontSize: 'medium.fontSize' }}
        >
          {t`New profile…`}
        </Button>
      ) : null}
    </Box>
  )
})

export function ProfilesPage() {
  const { t } = useLingui()
  const closeProfiles = useNav((s) => s.closeProfiles)
  const game = useCurrentGame()
  const profiles = useProfiles((s) => s.profiles)
  useProfilePageBadges(game)
  const budgets = useBudgets(
    game,
    profiles.map((p) => `${p.id}:${p.entries?.length ?? 0}`).join(','),
  )
  const damaged = useProfiles((s) => s.damaged)
  const reorder = useProfiles((s) => s.reorder)
  const loadTrash = useProfiles((s) => s.loadTrash)
  const [creating, setCreating] = useState(false)
  const openCreate = useCallback(() => setCreating(true), [])
  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 4 } }),
    useSensor(KeyboardSensor, { coordinateGetter: sortableKeyboardCoordinates }),
  )
  const announcements = useDragAnnouncements(
    useCallback(
      (id: UniqueIdentifier) => profiles.find((p) => p.id === id)?.name ?? String(id),
      [profiles],
    ),
  )
  useEffect(() => {
    loadTrash().catch(reportUnexpected)
  }, [loadTrash])
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const typing = e.target instanceof HTMLElement ? e.target : null
      if (isTypingTarget(typing)) {
        return
      }
      if (shouldLeavePageOnEscape(e, dialogOpen())) {
        closeProfiles()
      }
    }
    globalThis.addEventListener('keydown', onKey)
    return () => globalThis.removeEventListener('keydown', onKey)
  }, [closeProfiles])
  const onDragEnd = ({ active, over }: DragEndEvent) => {
    if (!over || active.id === over.id) {
      return
    }
    const ids = profiles.map((p) => p.id)
    reorder(arrayMove(ids, ids.indexOf(String(active.id)), ids.indexOf(String(over.id)))).catch(
      reportUnexpected,
    )
  }
  return (
    <Box sx={{ height: '100%', display: 'flex', flexDirection: 'column' }}>
      <ProfilesHeader
        onBack={closeProfiles}
        onCreate={profiles.length === 0 && damaged.length === 0 ? undefined : openCreate}
      />
      <FindModSearch profiles={profiles} />
      <Box
        sx={{
          flex: 1,
          minHeight: 0,
          overflow: 'auto',
          display: 'grid',
          gridTemplateColumns: 'minmax(0, 1fr) 340px',
          alignContent: 'start',
          gap: space.pad,
          px: space.pad,
          pt: space.pad,
          pb: space.pad,
          [compact]: { gridTemplateColumns: 'minmax(0, 1fr)' },
        }}
      >
        <Box sx={{ flex: 1, minWidth: 0 }}>
          <Damaged />
          {profiles.length === 0 && damaged.length === 0 ? (
            <EmptyState
              compact={true}
              icon={<Plus />}
              title={t`No profiles yet`}
              action={
                <Button
                  variant="contained"
                  startIcon={<Plus size={16} />}
                  onClick={() => setCreating(true)}
                >{t`New profile…`}</Button>
              }
            >
              {t`Create a profile to manage a set of mods.`}
            </EmptyState>
          ) : (
            <DndContext
              sensors={sensors}
              collisionDetection={closestCenter}
              accessibility={{ announcements }}
              onDragEnd={onDragEnd}
            >
              <SortableContext
                items={profiles.map((p) => p.id)}
                strategy={verticalListSortingStrategy}
              >
                {profiles.map((p) => (
                  <ProfileRow key={p.id} profile={p} budget={budgets.get(p.id)} />
                ))}
              </SortableContext>
            </DndContext>
          )}
        </Box>
        <Box
          sx={{
            display: 'flex',
            flexDirection: 'column',
            gap: space.pad,
            width: 340,
            flexShrink: 0,
          }}
        >
          <SavedGroupsSection game={game} profiles={profiles} />
          <RecentChanges game={game} />
          <Trash />
        </Box>
      </Box>
      <NewProfileDialog open={creating} onClose={() => setCreating(false)} />
    </Box>
  )
}

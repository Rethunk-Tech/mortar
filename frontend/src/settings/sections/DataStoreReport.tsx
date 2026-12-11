import type { I18n } from '@lingui/core'
import { msg, plural } from '@lingui/core/macro'
import { useLingui } from '@lingui/react/macro'
import { Box, Button, Checkbox, Skeleton } from '@mui/material'
import { memo, type ReactNode, useCallback, useState } from 'react'
import type { Preview } from '../../../bindings/github.com/Rethunk-Tech/mortar/internal/datasvc/models.ts'
import {
  Cleanup,
  CleanupPreview,
  RemoveItems,
  Report,
} from '../../../bindings/github.com/Rethunk-Tech/mortar/internal/datasvc/service.ts'
import type { Item } from '../../../bindings/github.com/Rethunk-Tech/mortar/internal/store/models.ts'
import { sourceLabel } from '../../brand/sources/sourceLabel.ts'
import { gameInfo } from '../../games/info.ts'
import { formatBytes } from '../../i18n/bytes.ts'
import { When } from '../../i18n/When.tsx'
import { parseNexusKey } from '../../mods/nexusKey.ts'
import { AfterDelay } from '../../shell/AfterDelay.tsx'
import { AppDialog, DialogFooter } from '../../shell/dialog/AppDialog.tsx'
import { ConfirmationDialog } from '../../shell/dialog/ConfirmationDialog.tsx'
import { ErrorRetry } from '../../shell/ErrorRetry.tsx'
import { RefreshFailed } from '../../shell/RefreshFailed.tsx'
import { useLastGood, useLastGoodRefreshing } from '../../shell/useLastGood.ts'
import { space } from '../../theme/density.ts'
import { reportUnexpected } from '../../toasts/report.ts'
import { useToasts } from '../../toasts/store.ts'
import { usePending } from '../../toasts/usePending.ts'
import { nowrap } from './dataStyles.ts'
import { groupLeftovers, type LeftoverGroup, removable, type Sel } from './storeReport.ts'

// The key the cleanup dialog's report is last-good under, read again from its own hook.
const DATA_STORE_KEY = 'data-store-report'

function leftoverLabel(i18n: I18n, kind: LeftoverGroup['kind']): string {
  switch (kind) {
    case 'nexus':
      return i18n._(msg`Cached ${{ source: sourceLabel('nexus') }} mod details`)
    case 'github':
      return i18n._(msg`Cached ${{ source: sourceLabel('github') }} release lists`)
    case 'temp':
      return i18n._(msg`Unfinished downloads and temporary files`)
    default:
      return i18n._(msg`Other cached data`)
  }
}

// A name for an item the store has none for: a Nexus file, a loader's installer or bundled mods, or Mortar's bridge.
function itemName(i18n: I18n, game: string, item: Item): string {
  if (item.name) {
    return item.name
  }
  const id = parseNexusKey(item.key)?.modID
  if (id !== undefined) {
    return i18n._(msg`${{ source: sourceLabel('nexus') }} mod ${{ id }}`)
  }
  const loader = gameInfo(game)?.loaders?.find((l) => item.key.startsWith(`${l.id}-`))
  if (loader) {
    return `${loader.name} ${item.key.slice(loader.id.length + 1)}`
  }
  return item.key.startsWith('bridge-') ? i18n._(msg`Mortar bridge`) : item.key
}

function Row({
  checked,
  onToggle,
  title,
  detail,
  size,
}: {
  checked: boolean
  onToggle: (on: boolean) => void
  title: string
  detail: ReactNode
  size: number
}) {
  return (
    <Box
      component="label"
      sx={{
        display: 'flex',
        alignItems: 'center',
        gap: space.gap,
        minHeight: space.row,
        px: space.pad,
        borderRadius: '6px',
        cursor: 'pointer',
        '&:hover': { bgcolor: 'action.hover' },
      }}
    >
      <Checkbox size="small" checked={checked} onChange={(ev) => onToggle(ev.target.checked)} />
      <Box
        title={title}
        sx={{
          flex: 1,
          minWidth: 0,
          fontSize: 'lead.fontSize',
          ...nowrap,
          overflow: 'hidden',
          textOverflow: 'ellipsis',
        }}
      >
        {title}
      </Box>
      <Box sx={{ flexShrink: 0, fontSize: 'base.fontSize', color: 'text.secondary', ...nowrap }}>
        {detail}
      </Box>
      <Box
        sx={{
          flexShrink: 0,
          width: 96,
          textAlign: 'right',
          fontSize: 'lead.fontSize',
          fontWeight: 600,
          fontVariantNumeric: 'tabular-nums',
        }}
      >
        {formatBytes(size)}
      </Box>
    </Box>
  )
}

function Section({
  title,
  total,
  children,
}: {
  title: string
  total: number
  children: ReactNode
}) {
  return (
    <Box sx={{ display: 'flex', flexDirection: 'column' }}>
      <Box
        sx={{
          display: 'flex',
          justifyContent: 'space-between',
          fontSize: 'small.fontSize',
          fontWeight: 700,
          letterSpacing: '0.06em',
          textTransform: 'uppercase',
          color: 'text.secondary',
          px: space.pad,
          pt: space.pad,
          pb: 0.5,
        }}
      >
        <span>{title}</span>
        <Box component="span" sx={{ fontVariantNumeric: 'tabular-nums' }}>
          {formatBytes(total)}
        </Box>
      </Box>
      {children}
    </Box>
  )
}

function useCleanupData(open: boolean) {
  const { data, error, at, reload } = useLastGood<{
    store: { unused: Sel[]; older: Sel[] }
    preview: Preview
  }>(
    DATA_STORE_KEY,
    open
      ? () =>
          Promise.all([Report(), CleanupPreview()]).then(([rep, preview]) => ({
            store: removable(rep),
            preview,
          }))
      : null,
    [open],
  )
  const load = useCallback(() => {
    reload().catch(reportUnexpected)
  }, [reload])
  const running = useLastGoodRefreshing(open ? DATA_STORE_KEY : null)
  return {
    store: data?.store ?? null,
    preview: data?.preview ?? null,
    load,
    // Deleting acts on the list shown, so it waits for the re-read.
    refreshing: running && data !== null,
    error: data === null ? error : null,
    stale: data === null ? null : error,
    at,
  }
}

// Memoised with a stable `toggle`, so one click redraws the clicked row.
function StoreItem({
  s,
  checked,
  toggle,
  older,
}: {
  s: Sel
  checked: boolean
  toggle: (id: string, on: boolean) => void
  older: boolean
}) {
  const { t, i18n } = useLingui()
  let detail: ReactNode = older ? t`a newer copy is kept` : ''
  if (!older && s.item.lastUsed) {
    detail = <When value={s.item.lastUsed} />
  }
  return (
    <Row
      checked={checked}
      onToggle={(on) => toggle(s.id, on)}
      title={
        s.item.version
          ? `${itemName(i18n, s.game, s.item)} ${s.item.version}`
          : itemName(i18n, s.game, s.item)
      }
      detail={detail}
      size={s.item.size}
    />
  )
}
const ItemRow = memo(StoreItem)

function CleanupBody({
  store,
  leftovers,
  picked,
  setPicked,
  toggle,
}: {
  store: { unused: Sel[]; older: Sel[] } | null
  leftovers: LeftoverGroup[]
  picked: Set<string>
  setPicked: (next: Set<string>) => void
  toggle: (id: string, on: boolean) => void
}) {
  const { t, i18n } = useLingui()
  if (store === null) {
    return (
      <AfterDelay>
        <Skeleton height={44} />
      </AfterDelay>
    )
  }
  const items = [...store.unused, ...store.older]
  const allIds = [...items.map((s) => s.id), ...leftovers.map((g) => g.kind)]
  const sum = (rows: Sel[]) => rows.reduce((n, s) => n + s.item.size, 0)
  if (allIds.length === 0) {
    return (
      <Box
        sx={{ fontSize: 'lead.fontSize', px: space.pad, py: space.pad }}
      >{t`Nothing to clean up.`}</Box>
    )
  }
  return (
    <>
      <Row
        checked={allIds.every((id) => picked.has(id))}
        onToggle={(on) => setPicked(on ? new Set(allIds) : new Set())}
        title={t`Select all`}
        detail=""
        size={sum(items) + leftovers.reduce((n, g) => n + g.size, 0)}
      />
      {store.unused.length > 0 ? (
        <Section title={t`Mods no profile uses`} total={sum(store.unused)}>
          {store.unused.map((s) => (
            <ItemRow key={s.id} s={s} checked={picked.has(s.id)} toggle={toggle} older={false} />
          ))}
        </Section>
      ) : null}
      {store.older.length > 0 ? (
        <Section title={t`Older copies of the same mod`} total={sum(store.older)}>
          {store.older.map((s) => (
            <ItemRow key={s.id} s={s} checked={picked.has(s.id)} toggle={toggle} older={true} />
          ))}
        </Section>
      ) : null}
      {leftovers.length > 0 ? (
        <Section title={t`Leftover files`} total={leftovers.reduce((n, g) => n + g.size, 0)}>
          {leftovers.map((g) => (
            <Row
              key={g.kind}
              checked={picked.has(g.kind)}
              onToggle={(on) => toggle(g.kind, on)}
              title={leftoverLabel(i18n, g.kind)}
              detail={plural({ count: g.items.length }, { one: '# file', other: '# files' })}
              size={g.size}
            />
          ))}
        </Section>
      ) : null}
    </>
  )
}

function CleanupDialog({
  open,
  onClose,
  onChanged,
}: {
  open: boolean
  onClose: () => void
  onChanged: () => void
}) {
  const { t } = useLingui()
  const { store, preview, load, refreshing, error, stale, at } = useCleanupData(open)
  const [picked, setPicked] = useState<Set<string>>(new Set())
  const [confirm, setConfirm] = useState(false)
  const [busy, runCleanup] = usePending()
  const items = [...(store?.unused ?? []), ...(store?.older ?? [])]
  const leftovers = groupLeftovers(preview)
  const close = () => {
    setPicked(new Set())
    onClose()
  }
  const toggle = useCallback(
    (id: string, on: boolean) =>
      setPicked((cur) => {
        const next = new Set(cur)
        if (on) {
          next.add(id)
        } else {
          next.delete(id)
        }
        return next
      }),
    [],
  )
  const chosenItems = items.filter((s) => picked.has(s.id))
  const chosenLeftovers = leftovers.filter((g) => picked.has(g.kind))
  const bytes =
    chosenItems.reduce((n, s) => n + s.item.size, 0) +
    chosenLeftovers.reduce((n, g) => n + g.size, 0)
  const run = () => {
    const byGame = Map.groupBy(chosenItems, (s) => s.game)
    const files = chosenLeftovers.flatMap((g) => g.items)
    runCleanup(() =>
      Promise.all([
        ...[...byGame.entries()].map(([game, chosen]) =>
          RemoveItems(
            game,
            chosen.map((s) => s.item.key),
          ),
        ),
        ...(preview && files.length > 0
          ? [Cleanup({ ...preview, items: files, total: files.reduce((n, f) => n + f.size, 0) })]
          : []),
      ]).then(() => {
        setConfirm(false)
        setPicked(new Set())
        load()
        close()
        onChanged()
        useToasts
          .getState()
          .push({ kind: 'success', title: t`Freed ${{ size: formatBytes(bytes) }}` })
      }),
    )
  }
  return (
    <AppDialog
      open={open}
      onClose={close}
      title={t`Clean up storage`}
      size="lg"
      footer={
        <DialogFooter
          aside={
            picked.size > 0
              ? `${t`${{ count: picked.size }} selected`} · ${formatBytes(bytes)}`
              : ''
          }
        >
          <Button onClick={close}>{t`Close`}</Button>
          <Button
            variant="contained"
            color="error"
            disabled={picked.size === 0 || refreshing}
            onClick={() => setConfirm(true)}
          >
            {t`Delete`}
          </Button>
        </DialogFooter>
      }
    >
      <Box sx={{ display: 'flex', flexDirection: 'column' }}>
        {error ? (
          <ErrorRetry error={error} onRetry={load} />
        ) : (
          <>
            <RefreshFailed error={stale} at={at} onRetry={load} />
            <CleanupBody
              store={store}
              leftovers={leftovers}
              picked={picked}
              setPicked={setPicked}
              toggle={toggle}
            />
          </>
        )}
      </Box>
      <ConfirmationDialog
        open={confirm}
        title={t`Delete the selected items?`}
        body={t`This frees ${{ size: formatBytes(bytes) }}. Deleted mods download again if a profile needs them later.`}
        confirmLabel={t`Delete`}
        tone="danger"
        busy={busy}
        onCancel={() => setConfirm(false)}
        onConfirm={run}
      />
    </AppDialog>
  )
}

export { CleanupDialog }

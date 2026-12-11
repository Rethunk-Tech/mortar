import { useLingui } from '@lingui/react/macro'
import { Alert, Box, Button, IconButton, MenuItem, TextField, Typography } from '@mui/material'
import { CircleHelp, Crown, RotateCcw, ThumbsUp } from 'lucide-react'
import {
  memo,
  type RefObject,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react'
import type { HostValue } from '../../../bindings/github.com/Rethunk-Tech/mortar/internal/configsvc/models.ts'
import type { Mod } from '../../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/models.ts'
import { openProfileOf, useProfiles } from '../../profiles/store.ts'
import { useSettings } from '../../settings/store.ts'
import { ConfirmationDialog } from '../../shell/dialog/ConfirmationDialog.tsx'
import { ErrorRetry } from '../../shell/ErrorRetry.tsx'
import { OfflineGate } from '../../shell/OfflineGate.tsx'
import { SearchField } from '../../shell/SearchField.tsx'
import { Tooltip } from '../../shell/Tooltip.tsx'
import { OnlyHereFileButton } from '../../sync/pins.tsx'
import { space } from '../../theme/density.ts'
import { reportUnexpected } from '../../toasts/report.ts'
import { PresetsButton } from '../ConfigPresets.tsx'
import { localId } from '../dependents.ts'
import { LockedReason } from '../LockedReason.tsx'
import { lockedHint } from '../lockedHint.ts'
import { configApi } from './api.ts'
import { showsOneFile, useConfigList } from './configList.ts'
import { useConfigGameRunning, useConfigLocked } from './configLocked.ts'
import { formatValue } from './convert.ts'
import { filterFile, humanizeKey, isModified, modifiedCount } from './entries.ts'
import { useHostValues } from './hostValues.ts'
import { SaveHostValues } from './SaveHostValues.tsx'
import { SectionNav } from './SectionNav.tsx'
import { type Target, useTypedConfig } from './store.ts'
import { DiscardTextDialog, TextFile } from './TextFile.tsx'
import type { ConfigEntry } from './types.ts'
import { EntryWidget } from './Widgets.tsx'

const FILE_PICKER_WIDTH_PX = 260
const EntryRow = memo(function EntryRow({
  section,
  entry,
  host,
}: {
  section: string
  entry: ConfigEntry
  host: HostValue | undefined
}) {
  const { t } = useLingui()
  const set = useTypedConfig((s) => s.set)
  const reset = useTypedConfig((s) => s.reset)
  const error = useTypedConfig((s) => s.errors[`${s.current}/${section}/${entry.key}`] ?? '')
  const locked = useConfigLocked()
  return (
    <Box
      className="entry-row"
      sx={{
        display: 'grid',
        gridTemplateColumns: 'minmax(0, 1fr) auto 28px',
        alignItems: 'center',
        columnGap: 1.5,
        minHeight: space.row,
        px: space.pad,
        py: 0.5,
        borderRadius: '6px',
        bgcolor: 'var(--mortar-overlay-30)',
      }}
    >
      <Box sx={{ display: 'flex', alignItems: 'center', gap: 0.75, minWidth: 0 }}>
        {entry.sync ? <SyncIcon level={entry.sync} /> : null}
        <Typography title={entry.key} sx={{ overflowWrap: 'normal', wordBreak: 'normal' }}>
          {entry.label || humanizeKey(entry.key)}
        </Typography>
        {entry.description ? (
          <Tooltip title={entry.description} describeChild={true}>
            <IconButton
              size="small"
              aria-label={t`About ${{ key: entry.key }}`}
              sx={{ color: 'text.secondary' }}
            >
              <CircleHelp size={14} />
            </IconButton>
          </Tooltip>
        ) : null}
      </Box>
      {entry.readOnly ? (
        <Typography
          sx={{ fontSize: 'base.fontSize', color: 'text.secondary' }}
        >{t`Change it in the game`}</Typography>
      ) : (
        <OfflineGate reason={locked ? t(lockedHint) : ''}>
          <EntryWidget
            entry={entry}
            label={entry.label || entry.key}
            onChange={(v) => set(section, entry.key, v)}
          />
        </OfflineGate>
      )}
      {isModified(entry) ? (
        <Tooltip title={entry.pending ? t`Keep the game's current value` : t`Reset to default`}>
          <IconButton
            size="small"
            aria-label={
              entry.pending
                ? t`Discard the change to ${{ name: entry.label || entry.key }}`
                : t`Reset ${{ key: entry.key }} to its default`
            }
            disabled={locked}
            onClick={() => reset(section, entry.key)}
          >
            <RotateCcw size={14} />
          </IconButton>
        </Tooltip>
      ) : (
        <span />
      )}
      {entry.pending ? (
        <Typography
          sx={{ gridColumn: '1 / -1', fontSize: 'small.fontSize', color: 'text.secondary' }}
        >
          {t`Applied when the game next starts`}
        </Typography>
      ) : null}
      {host && host.value.toLowerCase() !== formatValue(entry.value).toLowerCase() ? (
        <Typography
          sx={{ gridColumn: '1 / -1', fontSize: 'small.fontSize', color: 'text.secondary' }}
        >
          {host.inUse
            ? t`Host's value: ${{ value: host.value }}`
            : t`Host recommends: ${{ value: host.value }}`}
        </Typography>
      ) : null}
      {entry.note ? (
        <Typography
          sx={{ gridColumn: '1 / -1', fontSize: 'small.fontSize', color: 'warning.main' }}
        >
          {t`The game could not apply the last change: ${{ reason: entry.note }}`}
        </Typography>
      ) : null}
      {error ? (
        <Typography
          role="alert"
          sx={{ gridColumn: '1 / -1', fontSize: 'small.fontSize', color: 'error.main' }}
        >
          {t`Could not save: ${error}`}
        </Typography>
      ) : null}
    </Box>
  )
})

// A shared setting's level as a small icon before its name: a crown when the host's value always wins, a thumbs-up when
// the host only recommends it. The tooltip names it and says what it means.
function SyncIcon({ level }: { level: 'hostEnforced' | 'hostRecommended' }) {
  const { t } = useLingui()
  const enforced = level === 'hostEnforced'
  const label = enforced ? t`Host enforced` : t`Host recommended`
  const Icon = enforced ? Crown : ThumbsUp
  return (
    <Tooltip
      title={
        enforced
          ? t`Host enforced: while you are in a game, the host's value replaces yours.`
          : t`Host recommended: while you are in a game, you use the host's value unless you disable Follow host recommendations in ConfigSync.`
      }
    >
      <Box
        component="span"
        role="img"
        aria-label={label}
        tabIndex={0}
        // The padding a small IconButton has, so the gap to the name matches the name's gap to its ? button; the
        // negative margin keeps the icon's edge where the row starts.
        sx={{
          display: 'inline-flex',
          p: '5px',
          ml: '-5px',
          color: enforced ? 'warning.main' : 'text.secondary',
          '&:focus-visible': { outline: '2px solid', outlineColor: 'primary.main' },
        }}
      >
        <Icon size={14} aria-hidden={true} />
      </Box>
    </Tooltip>
  )
}

type PaneFile = ReturnType<typeof useTypedConfig.getState>['files'][number]

function Toolbar({
  modName,
  target,
  file,
  files,
  mod,
  single,
  query,
  onQuery,
  onSelect,
  onReset,
  onDelete,
}: {
  modName: string
  target: Target
  file: PaneFile | undefined
  files: PaneFile[]
  mod: Mod | null
  single: boolean
  query: string
  onQuery: (query: string) => void
  onSelect: (name: string) => void
  onReset: () => void
  onDelete?: (() => void) | undefined
}) {
  const { t } = useLingui()
  const locked = useConfigLocked()
  const labelOf = (f: PaneFile) => (f.format === 'gmcm' ? t`In-game menu` : f.label || f.name)
  const labels = files.map(labelOf)
  // Two files labelled alike (one plugin's .cfg and .json) are told apart by their file names.
  const fileLabel = (f: PaneFile) =>
    labels.filter((l) => l === labelOf(f)).length > 1 ? f.name : labelOf(f)
  // One file is named; several are picked from a dropdown in the same place, so the editor keeps the width.
  return (
    <Box
      sx={{
        display: 'flex',
        alignItems: 'center',
        gap: space.gap,
        px: space.pad,
        py: space.gap,
        // The buttons match the search field's height.
        '& .MuiButton-root': { height: space.control },
      }}
    >
      {/* The list's filter can hide the chosen mod, so the pane names what it edits. */}
      {modName ? (
        <Typography
          noWrap={true}
          title={modName}
          sx={{ fontWeight: 600, flexShrink: 1, minWidth: 0 }}
        >
          {modName}
        </Typography>
      ) : null}
      <Box sx={{ flex: 1, minWidth: 0 }}>
        {single ? (
          <Typography
            noWrap={true}
            title={file?.name ?? ''}
            sx={{ fontSize: 'small.fontSize', color: 'text.secondary' }}
          >
            {file ? fileLabel(file) : ''}
          </Typography>
        ) : (
          <TextField
            select={true}
            size="small"
            value={file?.name ?? ''}
            onChange={(e) => onSelect(e.target.value)}
            slotProps={{ htmlInput: { 'aria-label': t`Config file` } }}
            sx={{ minWidth: FILE_PICKER_WIDTH_PX, maxWidth: '100%' }}
          >
            {files.map((f) => (
              <MenuItem key={f.name} value={f.name} title={f.name}>
                {fileLabel(f)}
              </MenuItem>
            ))}
          </TextField>
        )}
      </Box>
      {onDelete ? (
        <Button variant="outlined" color="error" size="small" onClick={onDelete}>
          {t`Delete file`}
        </Button>
      ) : null}
      {file?.format === 'text' ? null : (
        <>
          <SearchField
            label={t`Search entries`}
            value={query}
            onChange={onQuery}
            sx={{ width: 260 }}
          />
          {file?.format !== 'smapi' || !mod ? null : <PresetsButton mod={mod} />}
          {file && file.format !== 'gmcm' && file.format !== 'text' ? (
            <OnlyHereFileButton
              game={target.game}
              profile={target.profile}
              file={file.format === 'smapi' ? `${localId(target.id)}/${file.name}` : file.name}
            />
          ) : null}
          <LockedReason locked={locked}>
            <Button
              variant="outlined"
              size="small"
              disabled={!file || modifiedCount(file) === 0 || locked}
              onClick={onReset}
            >
              {t`Reset all`}
            </Button>
          </LockedReason>
        </>
      )}
    </Box>
  )
}

// A file this long gets the list of its sections beside the entries.
const NAV_MIN_SECTIONS = 6
const NAV_MIN_SCREENS = 2
// On a window this wide, centred controls sit mid-row instead of at the far right.
const CENTRED_FROM = '@media (min-width: 1440px)'

// Whether the file is long enough for the section list: many sections, or more than two screens of entries.
function useLongFile(list: RefObject<HTMLElement | null>, sections: number, entries: number) {
  const [long, setLong] = useState(false)
  useLayoutEffect(() => {
    const el = list.current
    setLong(
      sections >= NAV_MIN_SECTIONS ||
        (entries > 0 && el !== null && el.scrollHeight > NAV_MIN_SCREENS * el.clientHeight),
    )
  }, [list, sections, entries])
  return long
}

function Sections({
  shown,
  all,
}: {
  shown: ReturnType<typeof filterFile> | null
  all: PaneFile | undefined
}) {
  const { t } = useLingui()
  const list = useRef<HTMLElement | null>(null)
  const centred = useSettings((s) => s.centerConfigControls)
  const names = useMemo(
    () => (shown?.sections ?? []).map((s) => s.name).filter((n) => n !== ''),
    [shown],
  )
  const entries = (shown?.sections ?? []).reduce((n, s) => n + s.entries.length, 0)
  const long = useLongFile(list, names.length, entries)
  const host = useHostValues(
    (all?.sections ?? []).some((s) => s.entries.some((e) => e.sync !== undefined)),
  )
  return (
    <>
      <Box
        ref={list}
        sx={{
          flex: 1,
          minWidth: 0,
          overflowY: 'auto',
          p: space.pad,
          display: 'flex',
          flexDirection: 'column',
          gap: space.gap,
          ...(centred ? { [CENTRED_FROM]: { '& .entry-row': { pr: '45%' } } } : {}),
        }}
      >
        <SaveHostValues host={host} />
        {shown?.sections.map((section) => (
          <Box
            key={section.name}
            component="section"
            data-section={section.name}
            sx={{ display: 'flex', flexDirection: 'column', gap: 0.5 }}
          >
            {section.name ? (
              <Typography
                component="h2"
                sx={{ fontSize: 'large.fontSize', fontWeight: 600, mt: space.gap }}
              >
                {section.name}
              </Typography>
            ) : null}
            {section.entries.map((entry) => (
              <EntryRow
                key={entry.key}
                section={section.name}
                entry={entry}
                host={host.get(`${section.name}/${entry.key}`)}
              />
            ))}
          </Box>
        ))}
        {shown && shown.sections.length === 0 ? (
          <Typography sx={{ color: 'text.secondary' }}>{t`No entries match.`}</Typography>
        ) : null}
      </Box>
      {long && names.length > 1 ? <SectionNav list={list} names={names} /> : null}
    </>
  )
}

// Whether the shown text file has unsaved edits; the Config page's list asks the store before it switches mods.
function useTextDirty(file: string): [boolean, (dirty: boolean) => void] {
  const [dirty, setDirty] = useState(false)
  const setDirtyFile = useConfigList((s) => s.setTextDirty)
  const onDirty = useCallback(
    (d: boolean) => {
      setDirty(d)
      setDirtyFile(d ? file : '')
    },
    [file, setDirtyFile],
  )
  return [dirty, onDirty]
}

function RunningWarning() {
  const { t } = useLingui()
  return useConfigGameRunning() ? (
    <Alert variant="compact" severity="warning" sx={{ mx: space.gutter }}>
      {t`The game is running. Most mods read their settings when the game starts, so a change here may wait for the next start, and a mod that saves its settings in the game can write over it.`}
    </Alert>
  ) : null
}

// The editor of one selection's config files, beside the Config page's list. A selection without a mod (the unowned
// .cfg files) opens on `file` and offers no presets.
export function ConfigPane({
  name,
  mod,
  target,
  file: initialFile,
  landing,
}: {
  name: string
  mod: Mod | null
  target: Target
  file?: string
  /** The file and search to open on, from a setting found by the profile-wide search. */
  landing?: { file: string; query: string }
}) {
  const { t } = useLingui()
  const files = useTypedConfig((s) => s.files)
  const current = useTypedConfig((s) => s.current)
  const loadError = useTypedConfig((s) => s.loadError)
  const select = useTypedConfig((s) => s.select)
  const open = useTypedConfig((s) => s.open)
  const { game, profile, key, id } = target
  useEffect(() => {
    open({ game, profile, key, id }, landing?.file ?? initialFile).catch(reportUnexpected)
  }, [open, game, profile, key, id, initialFile, landing?.file])
  const reload = () => {
    open(target, landing?.file ?? initialFile).catch(reportUnexpected)
  }
  const resetAll = useTypedConfig((s) => s.resetAll)
  const [query, setQuery] = useState(landing?.query ?? '')
  const [confirming, setConfirming] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const [textDirty, onDirty] = useTextDirty(current)
  const [switchTo, setSwitchTo] = useState<string | null>(null)
  // A preset applied from here rewrites the file, so the profile's change time rereads it.
  const updated = useProfiles((st) => openProfileOf(st)?.updated)
  const seenUpdated = useRef(updated)
  useEffect(() => {
    if (updated === seenUpdated.current) {
      return
    }
    seenUpdated.current = updated
    const shown = useTypedConfig.getState().current
    if (shown !== '') {
      select(shown).catch(() => undefined)
    }
  }, [updated, select])
  const file = files.find((f) => f.name === current)
  const single = showsOneFile(files.length, initialFile)
  return (
    <Box
      aria-label={t`Config of ${name}`}
      role="region"
      sx={{ flex: 1, minHeight: 0, display: 'flex', flexDirection: 'column' }}
    >
      <Toolbar
        modName={target.key ? name : ''}
        target={target}
        file={file}
        files={files}
        mod={mod}
        single={single}
        query={query}
        onQuery={setQuery}
        onSelect={(n) => {
          if (textDirty) {
            setSwitchTo(n)
            return
          }
          select(n).catch(() => undefined)
        }}
        onReset={() => setConfirming(true)}
        onDelete={!mod && initialFile ? () => setDeleting(true) : undefined}
      />
      {loadError ? (
        <Box sx={{ mx: space.gutter }}>
          <ErrorRetry error={loadError} onRetry={reload} />
        </Box>
      ) : null}
      {file && file.format !== 'gmcm' ? <RunningWarning /> : null}
      <Box sx={{ flex: 1, minHeight: 0, display: 'flex' }}>
        {file?.format === 'text' ? (
          <TextFile key={file.name} target={target} name={file.name} onDirty={onDirty} />
        ) : (
          <Sections shown={file ? filterFile(file, query) : null} all={file} />
        )}
      </Box>
      <DiscardTextDialog
        open={switchTo !== null}
        name={current}
        onCancel={() => setSwitchTo(null)}
        onConfirm={() => {
          if (switchTo !== null) {
            select(switchTo).catch(() => undefined)
          }
          setSwitchTo(null)
        }}
      />
      <ConfirmationDialog
        open={deleting}
        title={t`Delete ${{ name: initialFile ?? name }}?`}
        body={t`No mod owns this file. It is removed from this profile, and the game makes a new one if it needs it.`}
        confirmLabel={t`Delete`}
        tone="danger"
        onCancel={() => setDeleting(false)}
        onConfirm={() => {
          setDeleting(false)
          configApi
            .deleteUnowned(target, name)
            .then(() => {
              useConfigList.getState().select(profile, '')
              return useConfigList.getState().load(game, profile, '', true)
            })
            .catch(reportUnexpected)
        }}
      />
      <ConfirmationDialog
        open={confirming}
        title={t`Reset all entries?`}
        body={
          file?.format === 'gmcm'
            ? t`Every change waiting for the next start is discarded.`
            : t`Every entry in ${current} goes back to its default.`
        }
        confirmLabel={t`Reset all`}
        tone="warning"
        onCancel={() => setConfirming(false)}
        onConfirm={() => {
          setConfirming(false)
          resetAll().catch(() => undefined)
        }}
      />
    </Box>
  )
}

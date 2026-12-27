import { plural } from '@lingui/core/macro'
import { useLingui } from '@lingui/react/macro'
import { Box, Button, ListSubheader, MenuItem, TextField } from '@mui/material'
import { useLoaded } from '@rethunk/react-load-hooks'
import { type RefObject, useEffect, useId, useRef, useState } from 'react'
import type { StarterTemplate } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/components/models.ts'
import { PickFolder } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/picker/service.ts'
import {
  Duplicate,
  Rename,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/service.ts'
import type { SavedGroup } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/savedgroups/models.ts'
import {
  Apply,
  List as SavedGroupsList,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/savedgroups/service.ts'
import type { Template } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/templates/models.ts'
import {
  NewProfileFromTemplate,
  StarterTemplates,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/templates/service.ts'
import { savedGroupApplied } from '../groups/applied.ts'
import { savedGroupWants } from '../groups/missingWants.ts'
import { listNames } from '../i18n/list.ts'
import { useCurrentGame } from '../nav/currentGame.ts'
import { openProfileOf, useProfiles } from '../profiles/store.ts'
import { download } from '../queue/actions.ts'
import { Field, FormDialog, SelectField, TextInput } from '../shell/dialog/FormDialog.tsx'
import { starterWants } from '../templates/starterWants.ts'
import { ManageTemplatesDialog } from '../templates/TemplateDialogs.tsx'
import { useTemplates } from '../templates/useTemplates.ts'
import { space } from '../theme/density.ts'
import { reportUnexpected } from '../toasts/report.ts'
import { useToasts } from '../toasts/store.ts'
import { usePending } from '../toasts/usePending.ts'
import { groupStart, savedGroupOf } from './newProfileStart.ts'

const EMPTY = ''
// A template name cannot start with a control character, so this never collides with one.
const COPY = '\u0001copy'
// Starter ids are catalog ids, so this prefix keeps them apart from the user's template names.
const STARTER = '\u0001starter:'
const MANAGE = '\u0001manage'
const MAX_NAME = 60

function StartFromSelect({
  copyOf,
  names,
  starters,
  groups,
  value,
  disabled,
  onChange,
  onManage,
}: {
  /** Name of the open profile, or '' when none is open. */
  copyOf: string
  names: string[]
  starters: StarterTemplate[]
  groups: SavedGroup[]
  value: string
  disabled: boolean
  onChange: (value: string) => void
  onManage: () => void
}) {
  const { t } = useLingui()
  const chosen = starters.find((starter) => STARTER + starter.id === value)
  return (
    <SelectField
      label={t`Start from`}
      value={value}
      onChange={(next) => (next === MANAGE ? onManage() : onChange(next))}
      disabled={disabled}
      displayEmpty={true}
      hint={
        chosen
          ? t`${{ description: chosen.description }} Adds ${{ names: listNames((chosen.packages ?? []).map((p) => p.name)) }}.`
          : undefined
      }
    >
      <MenuItem value={EMPTY}>{t`Empty profile`}</MenuItem>
      {copyOf === '' ? null : <MenuItem value={COPY}>{t`Copy of ${{ name: copyOf }}`}</MenuItem>}
      {names.map((name) => (
        <MenuItem key={name} value={name}>
          {name}
        </MenuItem>
      ))}
      {groups.length === 0 ? null : <ListSubheader>{t`Saved groups`}</ListSubheader>}
      {groups.map((group) => (
        <MenuItem key={group.id} value={groupStart(group.id)}>
          {group.name}
        </MenuItem>
      ))}
      {starters.length === 0 ? null : <ListSubheader>{t`Starter templates`}</ListSubheader>}
      {starters.map((starter) => (
        <MenuItem key={starter.id} value={STARTER + starter.id}>
          {starter.name}
        </MenuItem>
      ))}
      <MenuItem value={MANAGE} sx={{ borderTop: 1, borderColor: 'divider', mt: 0.5 }}>
        {t`Manage templates…`}
      </MenuItem>
    </SelectField>
  )
}

// Creates an empty profile, then queues the starter's mods for it through the normal download path.
async function createFromStarter(
  name: string,
  starter: StarterTemplate,
  onCreated: () => void,
  folder: string,
) {
  await useProfiles.getState().create(name, folder)
  onCreated()
  const queued = await download(starterWants(starter))
  const mods = starter.packages ?? []
  useToasts.getState().push({
    kind: queued ? 'success' : 'warning',
    title: queued
      ? plural(
          { count: mods.length },
          {
            one: `Created ${name}; downloading # mod`,
            other: `Created ${name}; downloading # mods`,
          },
        )
      : plural(
          { count: mods.length },
          {
            one: `Created ${name}; # mod still to download`,
            other: `Created ${name}; # mods still to download`,
          },
        ),
  })
}

type Start = {
  template?: Template | undefined
  copyOf: string
  starter?: StarterTemplate | undefined
  savedGroup?: string | undefined
  /** Folder to keep the new profile in; '' keeps it in Mortar's data folder. */
  folder: string
}

// Creates the profile from a template and reports what is still to download.
async function createFromTemplate(
  game: string,
  template: Template,
  names: { name: string; created: string },
  onCreated: () => void,
) {
  const { name, created } = names
  const result = await NewProfileFromTemplate(game, template.name, name)
  onCreated()
  await useProfiles.getState().refresh()
  useProfiles.getState().open(result.profile.id)
  const missing = result.missing ?? []
  const wants = savedGroupWants(result.missingMods)
  const queued = wants.length > 0 && (await download(wants))
  let title = created
  if (missing.length > 0) {
    title = queued
      ? plural(
          { count: missing.length },
          {
            one: `Created ${name}; downloading # mod`,
            other: `Created ${name}; downloading # mods`,
          },
        )
      : plural(
          { count: missing.length },
          {
            one: `Created ${name}; # mod still to download`,
            other: `Created ${name}; # mods still to download`,
          },
        )
  }
  useToasts.getState().push({
    kind: missing.length > 0 && !queued ? 'warning' : 'success',
    title,
    changes: [result.profile.lastChange ?? ''],
  })
}

// onCreated runs as soon as the profile exists, so a later step that fails never leaves the dialog open to create it twice.
async function createFrom(
  game: string,
  name: string,
  start: Start,
  done: { created: string; onCreated: () => void },
) {
  const { created, onCreated } = done
  const { template, copyOf, starter, savedGroup, folder } = start
  if (starter) {
    await createFromStarter(name, starter, onCreated, folder)
  } else if (savedGroup) {
    await useProfiles.getState().create(name, folder)
    onCreated()
    const profileId = useProfiles.getState().openId
    savedGroupApplied(await Apply(game, savedGroup, profileId), profileId)
  } else if (copyOf !== '') {
    const copy = await Duplicate(game, copyOf)
    onCreated()
    await Rename(game, copy.id, name)
    await useProfiles.getState().refresh()
    useProfiles.getState().open(copy.id)
  } else if (template) {
    await createFromTemplate(game, template, { name, created }, onCreated)
  } else {
    await useProfiles.getState().create(name, folder)
    onCreated()
  }
}

function useCreate(game: string, onClose: () => void) {
  const { t } = useLingui()
  const [busy, run] = usePending()
  const submit = (name: string, start: Start) => {
    run(
      async () => {
        await createFrom(game, name, start, { created: t`Created ${name}`, onCreated: onClose })
      },
      { errorTitle: t`Could not create the profile` },
    )
  }
  return { busy, submit }
}

const NO_STARTING_POINTS = { starters: [] as StarterTemplate[], savedGroups: [] as SavedGroup[] }
const orNone = <T,>(read: Promise<T[] | null>) =>
  read
    .then((found) => found ?? [])
    .catch((error: unknown) => {
      reportUnexpected(error)
      return [] as T[]
    })

// The starter templates and saved groups a profile can start from, read together so the dialog redraws once.
function useStartingPoints(game: string, open: boolean) {
  return useLoaded(
    open && game
      ? () =>
          Promise.all([orNone(StarterTemplates(game)), orNone(SavedGroupsList(game))]).then(
            ([starters, savedGroups]) => ({ starters, savedGroups }),
          )
      : null,
    [game, open],
    NO_STARTING_POINTS,
  ).data
}

type Picked = {
  starter?: StarterTemplate | undefined
  group?: SavedGroup | undefined
}

// Loads the starter templates and saved groups itself, so their arrival redraws this field rather than the whole dialog;
// Create reads the starter or group `from` names through `picked`.
function StartFromField({
  game,
  open,
  from,
  templates,
  copyOf,
  copying,
  disabled,
  picked,
  onChange,
  onManage,
}: {
  game: string
  open: boolean
  from: string
  templates: Template[]
  copyOf: string
  copying: boolean
  disabled: boolean
  picked: RefObject<Picked>
  onChange: (value: string) => void
  onManage: () => void
}) {
  const { starters, savedGroups } = useStartingPoints(game, open)
  const starter = starters.find((candidate) => STARTER + candidate.id === from)
  const groupId = savedGroupOf(from)
  const group = savedGroups.find((candidate) => candidate.id === groupId)
  useEffect(() => {
    picked.current = { starter, group }
  })
  if (
    templates.length === 0 &&
    starters.length === 0 &&
    savedGroups.length === 0 &&
    copyOf === ''
  ) {
    return null
  }
  const known =
    templates.some((candidate) => candidate.name === from) || starter || group || copying
  return (
    <StartFromSelect
      copyOf={copyOf}
      names={templates.map((candidate) => candidate.name)}
      starters={starters}
      groups={savedGroups}
      value={known ? from : EMPTY}
      disabled={disabled}
      onChange={onChange}
      onManage={onManage}
    />
  )
}

/** Where the new profile's files live: Mortar's data folder until another is chosen. */
function FolderField({
  folder,
  busy,
  fixed,
  onPick,
}: {
  folder: string
  busy: boolean
  /** True for a copy or a template, which cannot be kept elsewhere. */
  fixed: boolean
  onPick: () => void
}) {
  const { t } = useLingui()
  const id = useId()
  return (
    <Field
      label={t`Folder`}
      htmlFor={id}
      hint={fixed ? t`A copy or a template always goes in Mortar's data folder.` : undefined}
    >
      <Box sx={{ display: 'flex', gap: space.gap }}>
        <TextField
          id={id}
          size="small"
          fullWidth={true}
          value={folder === '' ? t`In Mortar's data folder` : folder}
          title={folder}
          slotProps={{ input: { readOnly: true } }}
        />
        <Button variant="outlined" disabled={busy || fixed} onClick={onPick}>
          {t`Choose…`}
        </Button>
      </Box>
    </Field>
  )
}

export function NewProfileDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useLingui()
  const game = useCurrentGame()
  const { templates, reload } = useTemplates(game, open)
  const { busy, submit } = useCreate(game, onClose)
  const picked = useRef<Picked>({})
  const [name, setName] = useState('')
  const [from, setFrom] = useState(EMPTY)
  const [folder, setFolder] = useState('')
  const [managing, setManaging] = useState(false)
  useEffect(() => {
    if (open) {
      setName('')
      setFrom(EMPTY)
      setFolder('')
    }
  }, [open])
  const openId = useProfiles((s) => openProfileOf(s)?.id ?? '')
  const openName = useProfiles((s) => openProfileOf(s)?.name ?? '')
  const template = templates.find((candidate) => candidate.name === from)
  const copying = from === COPY && openId !== ''
  const trimmed = name.trim()
  const keptIn = copying || template ? '' : folder
  const onSubmit = () =>
    submit(trimmed, {
      template,
      copyOf: copying ? openId : '',
      starter: picked.current.starter,
      savedGroup: picked.current.group?.id,
      folder: keptIn,
    })
  const pickFolder = () =>
    PickFolder(t`Choose where the new profile lives`)
      .then((chosen) => chosen && setFolder(chosen))
      .catch(reportUnexpected)
  return (
    <>
      <FormDialog
        open={open}
        onClose={onClose}
        size="sm"
        title={t`New profile`}
        submitLabel={t`Create`}
        issue={trimmed === '' ? t`Name the profile.` : ''}
        dirty={trimmed !== ''}
        busy={busy}
        onSubmit={onSubmit}
      >
        <TextInput
          autoFocus={true}
          label={t`Profile name`}
          value={name}
          onChange={setName}
          maxLength={MAX_NAME}
        />
        <StartFromField
          game={game}
          open={open}
          from={from}
          templates={templates}
          copyOf={openId === '' ? '' : openName}
          copying={copying}
          disabled={busy}
          picked={picked}
          onChange={setFrom}
          onManage={() => setManaging(true)}
        />
        <FolderField
          folder={keptIn}
          busy={busy}
          fixed={copying || Boolean(template)}
          onPick={pickFolder}
        />
      </FormDialog>
      <ManageTemplatesDialog
        open={managing}
        game={game}
        templates={templates}
        onChanged={reload}
        onClose={() => setManaging(false)}
      />
    </>
  )
}

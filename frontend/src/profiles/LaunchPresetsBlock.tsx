import { useLingui } from '@lingui/react/macro'
import { Box, Button, Chip, MenuItem, Typography } from '@mui/material'
import { usePopoverAnchor } from '@rethunk/react-load-hooks'
import { useState } from 'react'
import type {
  LaunchPreset,
  Profile,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/models.ts'
import {
  AddLaunchPreset,
  SetDefaultLaunchPreset,
  SetLaunchPresets,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/service.ts'
import { AddLaunchPresetTemplate } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/settings/service.ts'
import { destructiveSx } from '../shell/destructive.ts'
import { ConfirmationDialog } from '../shell/dialog/ConfirmationDialog.tsx'
import { MenuButton } from '../shell/MenuButton.tsx'
import { space } from '../theme/density.ts'
import { reportError, reportUnexpected } from '../toasts/report.ts'
import { useToasts } from '../toasts/store.ts'
import { LaunchPresetDialog } from './LaunchPresetDialog.tsx'
import { LaunchPresetTemplatesDialog } from './LaunchPresetTemplatesDialog.tsx'
import { duplicatePreset } from './profilePresets.ts'
import { profileById, useProfiles } from './store.ts'

const NEW_PRESET: LaunchPreset = { id: '', name: '' }

function PresetRow({
  name,
  isDefault,
  onDefault,
  actions,
  onTemplate,
}: {
  name: string
  isDefault: boolean
  onDefault: () => void
  actions?: { edit: () => void; copy: () => void; remove: () => void }
  onTemplate: () => void
}) {
  const { t } = useLingui()
  const menu = usePopoverAnchor()
  const pick = (run: () => void) => () => {
    menu.hide()
    run()
  }
  return (
    <Box sx={{ display: 'flex', alignItems: 'center', gap: space.gap, py: 0.5 }}>
      <Typography title={name} noWrap={true} sx={{ flex: 1, minWidth: 0 }}>
        {name}
      </Typography>
      {isDefault ? (
        <Chip size="small" label={t`Default`} />
      ) : (
        <Button onClick={onDefault}>{t`Set as default`}</Button>
      )}
      <MenuButton
        menu={menu}
        size="small"
        label={t`More`}
        ariaLabel={t`More actions for ${{ name }}`}
      >
        {actions ? <MenuItem onClick={pick(actions.edit)}>{t`Edit…`}</MenuItem> : null}
        {actions ? <MenuItem onClick={pick(actions.copy)}>{t`Duplicate`}</MenuItem> : null}
        <MenuItem onClick={pick(onTemplate)}>{t`Save as template`}</MenuItem>
        {actions ? (
          <MenuItem sx={destructiveSx} onClick={pick(actions.remove)}>
            {t`Delete`}
          </MenuItem>
        ) : null}
      </MenuButton>
    </Box>
  )
}

/** The profile's preset writes; each replaces the stored profile with the one the backend returns. */
function usePresetActions(gameId: string, profileId: string) {
  const { t } = useLingui()
  const replace = useProfiles((s) => s.replace)
  const apply = (call: Promise<Profile>, title: string) => {
    call.then(replace).catch(reportError(title))
  }
  const save = (next: LaunchPreset[], nextDefault: string) =>
    apply(
      SetLaunchPresets(gameId, profileId, next, nextDefault),
      t`Could not save the launch presets`,
    )
  const setDefault = (id: string) =>
    apply(SetDefaultLaunchPreset(gameId, profileId, id), t`Could not set the default launch preset`)
  const saveTemplate = (
    name: string,
    spec: { options: string; prefix: string; env: string; showConsole: string },
  ) =>
    AddLaunchPresetTemplate(gameId, name, spec.options, spec.prefix, spec.env, spec.showConsole)
      .then(() =>
        useToasts
          .getState()
          .push({ kind: 'success', title: t`Saved ${name} as a launch preset template` }),
      )
      .catch(reportUnexpected)
  const addFromTemplate = (tpl: {
    name?: string
    options: string
    prefix: string
    env: string
    showConsole?: string
  }) =>
    apply(
      AddLaunchPreset(gameId, profileId, {
        id: '',
        name: tpl.name ?? '',
        launchOptions: tpl.options,
        launchPrefix: tpl.prefix,
        launchEnv: tpl.env,
        showConsole: tpl.showConsole ?? '',
      }),
      t`Could not add the launch preset`,
    )
  return { save, setDefault, saveTemplate, addFromTemplate }
}

/** Named launch presets of one profile; every change is saved at once, since Play lists them. */
function LaunchPresetsBlock({
  gameId,
  profileId,
  launchOptions,
  launchPrefix,
  launchEnv,
}: {
  gameId: string
  profileId: string
  launchOptions: string
  launchPrefix: string
  launchEnv: string
}) {
  const { t } = useLingui()
  const profile = useProfiles(profileById(profileId))
  const [editing, setEditing] = useState<LaunchPreset | null>(null)
  const [templates, setTemplates] = useState(false)
  const [removing, setRemoving] = useState<LaunchPreset | null>(null)
  const presets = profile?.launchPresets ?? []
  const defaultId = profile?.defaultLaunchPreset ?? ''
  const { save, setDefault, saveTemplate, addFromTemplate } = usePresetActions(gameId, profileId)
  const saveOne = (preset: LaunchPreset) => {
    setEditing(null)
    const exists = presets.some((p) => p.id === preset.id)
    const next = exists
      ? presets.map((p) => (p.id === preset.id ? preset : p))
      : [...presets, preset]
    return save(next, defaultId)
  }
  return (
    <Box sx={{ display: 'flex', flexDirection: 'column', gap: 2 }}>
      <Typography sx={{ fontSize: 'medium.fontSize', color: 'text.secondary' }}>
        {t`Launch options holds the Standard preset. Play uses the default preset; the Play menu can launch with another one once. Templates are game-wide and copied in.`}
      </Typography>
      <PresetRow
        name={t`Standard`}
        isDefault={!presets.some((p) => p.id === defaultId)}
        onDefault={() => setDefault('')}
        onTemplate={() =>
          saveTemplate(t`Standard`, {
            options: launchOptions,
            prefix: launchPrefix,
            env: launchEnv,
            showConsole: '',
          })
        }
      />
      {presets.map((preset) => (
        <PresetRow
          key={preset.id}
          name={preset.name}
          isDefault={preset.id === defaultId}
          onDefault={() => setDefault(preset.id)}
          onTemplate={() =>
            saveTemplate(preset.name, {
              options: preset.launchOptions ?? '',
              prefix: preset.launchPrefix ?? '',
              env: preset.launchEnv ?? '',
              showConsole: preset.showConsole ?? '',
            })
          }
          actions={{
            edit: () => setEditing(preset),
            copy: () => save([...presets, duplicatePreset(preset, presets)], defaultId),
            remove: () => setRemoving(preset),
          }}
        />
      ))}
      <Box sx={{ display: 'flex', gap: space.gap }}>
        <Button variant="outlined" onClick={() => setEditing(NEW_PRESET)}>{t`Add preset…`}</Button>
        <Button
          variant="outlined"
          onClick={() => setTemplates(true)}
        >{t`Add from game presets…`}</Button>
      </Box>
      <LaunchPresetTemplatesDialog
        open={templates}
        gameId={gameId}
        onClose={() => setTemplates(false)}
        onAdd={(tpl) => {
          setTemplates(false)
          addFromTemplate(tpl)
        }}
      />
      <LaunchPresetDialog
        open={editing !== null}
        preset={editing ?? NEW_PRESET}
        all={presets}
        onCancel={() => setEditing(null)}
        onSave={saveOne}
      />
      <ConfirmationDialog
        open={removing !== null}
        title={t`Delete ${{ name: removing?.name ?? '' }}?`}
        confirmLabel={t`Delete preset`}
        tone="danger"
        onCancel={() => setRemoving(null)}
        onConfirm={() => {
          const gone = removing
          setRemoving(null)
          if (gone) {
            save(
              presets.filter((p) => p.id !== gone.id),
              defaultId === gone.id ? '' : defaultId,
            )
          }
        }}
      />
    </Box>
  )
}

export { LaunchPresetsBlock }

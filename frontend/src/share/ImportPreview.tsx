import { useLingui } from '@lingui/react/macro'
import { Alert, Box, Checkbox, FormControlLabel, Typography } from '@mui/material'
import type { Mod } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/sharesvc/models.ts'
import { space } from '../theme/density.ts'
import { ProblemGroup } from './ImportProblems.tsx'
import { ModGroup, Tile } from './ImportTile.tsx'
import { problemMods, type ShownPreview } from './logic.ts'
import { useModNotes } from './useModNotes.ts'

/** A code's own files are programs nobody reviewed: no mod site scanned or signed them, so they install only on an
 * explicit opt-in, and the mods that bring them are not tiles until then. */
function CodeOptIn({
  files,
  on,
  onChange,
}: {
  files: readonly string[]
  on: boolean
  onChange: (on: boolean) => void
}) {
  const { t } = useLingui()
  return (
    <Alert severity="warning" sx={{ mb: 2 }}>
      <FormControlLabel
        control={<Checkbox checked={on} onChange={(e) => onChange(e.target.checked)} />}
        label={t`Install code (.dll) shipped inside this profile`}
      />
      <Typography variant="body2">
        {on
          ? t`These files come with the code rather than from a mod site. Untick the box unless you trust who sent it:`
          : t`Left out: these files come with the code rather than from a mod site. Tick the box only if you trust who sent it:`}
      </Typography>
      <Box component="ul" sx={{ m: 0, pl: space.gap }}>
        {files.map((f) => (
          <li key={f}>{f}</li>
        ))}
      </Box>
    </Alert>
  )
}

/** Every mod the import brings, grouped by what happens to it: problems first, then downloads, then installed. */
export function ImportMods({
  preview,
  mods,
  excluded,
  onToggle,
  withCode,
  onWithCode,
}: {
  preview: ShownPreview
  // The preview's mods without the dependencies the player chose not to add.
  mods: Mod[]
  excluded: ReadonlySet<string>
  onToggle: (key: string) => void
  withCode: boolean
  onWithCode: (on: boolean) => void
}) {
  const notes = useModNotes()
  const withProblems = problemMods(preview)
  const listed = new Set(withProblems.map((row) => row.key))
  const rest = mods.filter((m) => m.filesFrom !== 'code' && !listed.has(m.key))
  const coming = rest.filter((m) => m.state !== 'installed')
  const installed = rest.filter((m) => m.state === 'installed')
  const { t } = useLingui()
  return (
    <>
      {mods.some((m) => m.filesFrom === 'code') ? (
        <CodeOptIn files={preview.codeFiles ?? []} on={withCode} onChange={onWithCode} />
      ) : null}
      <ProblemGroup rows={withProblems} excluded={excluded} onToggle={onToggle} />
      {coming.length > 0 ? (
        <ModGroup title={t`${{ count: coming.length }} to download`}>
          {coming.map((m) => (
            <Tile
              key={m.key}
              id={m.key}
              name={m.name}
              mod={m}
              detail={notes(m)}
              checked={!excluded.has(m.key)}
              onToggle={() => onToggle(m.key)}
            />
          ))}
        </ModGroup>
      ) : null}
      {installed.length > 0 ? (
        <ModGroup
          title={t`${{ count: installed.length }} already installed`}
          hint={t`Nothing to download`}
        >
          {installed.map((m) => (
            <Tile key={m.key} id={m.key} name={m.name} mod={m} detail={notes(m)} />
          ))}
        </ModGroup>
      ) : null}
    </>
  )
}

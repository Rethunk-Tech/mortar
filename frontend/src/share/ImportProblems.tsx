import { plural } from '@lingui/core/macro'
import { useLingui } from '@lingui/react/macro'
import { Box, Link, Typography } from '@mui/material'
import { Info } from 'lucide-react'
import type { Problem } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/sharesvc/models.ts'
import { sourceLabel } from '../brand/sources/sourceLabel.ts'
import { openPage } from '../mods/menu.ts'
import { Fold } from '../shell/Fold.tsx'
import { space } from '../theme/density.ts'
import { ModGroup, Tile } from './ImportTile.tsx'
import { isNote, type ProblemMod, type ShownPreview } from './logic.ts'

function useProblemText() {
  const { t } = useLingui()
  return ({ kind, detail, site }: Problem) => {
    switch (kind) {
      case 'removed':
        return t`Removed from ${{ source: sourceLabel(site) }}`
      case 'not-on-source':
        return t`Not on ${{ source: sourceLabel(site) }}`
      case 'no-file':
        return t`Has no file Mortar can use in place of the one shared`
      case 'broken':
        return detail ? t`Broken: ${detail}` : t`Broken`
      case 'missing':
        return t`Needs ${detail}, which Mortar cannot install`
      case 'free':
        return t`Free account: one click on ${{ source: sourceLabel('nexus') }} per download`
      default:
        return t`Some files could not be checked against ${{ source: sourceLabel('nexus') }}, so a few may differ from what was shared.`
    }
  }
}

/** The mods with a problem, each saying what is wrong; the ones that could still be imported start unticked. */
export function ProblemGroup({
  rows,
  excluded,
  onToggle,
}: {
  rows: ProblemMod[]
  excluded: ReadonlySet<string>
  onToggle: (key: string) => void
}) {
  const { t } = useLingui()
  const text = useProblemText()
  if (rows.length === 0) {
    return null
  }
  return (
    <ModGroup
      warn={true}
      wide={true}
      title={plural({ count: rows.length }, { one: '# has a problem', other: '# have a problem' })}
      hint={rows.some((row) => row.importable) ? t`Left out unless you tick them` : undefined}
    >
      {rows.map(({ key, name, mod, problems, importable }) => (
        <Tile
          key={key}
          id={key}
          name={name}
          mod={mod}
          detail={
            problems.length === 0
              ? mod?.detail || t`Unavailable`
              : problems.map((p) => (
                  <Box key={`${p.kind}-${p.detail}`} component="span" sx={{ display: 'block' }}>
                    {text(p)}
                    {p.url && p.url !== mod?.pageUrl ? (
                      <Link
                        component="button"
                        onClick={(e) => {
                          e.stopPropagation()
                          openPage(p.url)
                        }}
                        sx={{ ml: 1, font: 'inherit', verticalAlign: 'baseline' }}
                      >
                        {t`Page`}
                      </Link>
                    ) : null}
                  </Box>
                ))
          }
          checked={!excluded.has(key)}
          onToggle={importable ? () => onToggle(key) : undefined}
        />
      ))}
    </ModGroup>
  )
}

/** Notes about the whole import: what a free account means for it, and files that could not be checked. */
export function ImportNotes({ problems }: { problems: Problem[] }) {
  const text = useProblemText()
  return problems.filter(isNote).map((p) => (
    <Box
      key={p.kind}
      sx={{ display: 'flex', alignItems: 'center', gap: space.gap, mb: 2, color: 'text.secondary' }}
    >
      <Info size={16} aria-hidden={true} />
      <Typography sx={{ fontSize: 'medium.fontSize' }}>{text(p)}</Typography>
    </Box>
  ))
}

function PathFold({ title, paths }: { title: string; paths: string[] }) {
  return paths.length === 0 ? null : (
    <Fold title={title}>
      <Box
        component="ul"
        sx={{ m: 0, pl: space.pad, fontSize: 'base.fontSize', color: 'text.secondary' }}
      >
        {paths.map((p) => (
          <li key={p}>{p}</li>
        ))}
      </Box>
    </Fold>
  )
}

/** The files that travel beside the mods, and the ones that did not, each list folded under its count. */
export function CarriedFiles({ preview }: { preview: ShownPreview }) {
  const { t } = useLingui()
  const changed = preview.changedFiles ?? []
  const settings = preview.skippedSettings ?? []
  const programs = preview.skippedPrograms ?? []
  if (changed.length + settings.length + programs.length === 0) {
    return null
  }
  return (
    <Box sx={{ mb: 2, ml: -0.5 }}>
      <PathFold
        title={plural(
          { count: changed.length },
          {
            one: '# file changed while playing is included',
            other: '# files changed while playing are included',
          },
        )}
        paths={changed}
      />
      <PathFold
        title={plural(
          { count: settings.length },
          {
            one: '# settings file was left out (too large)',
            other: '# settings files were left out (too large)',
          },
        )}
        paths={settings}
      />
      <PathFold
        title={t`${plural({ count: programs.length }, { one: '# program file was', other: '# program files were' })} left out; Mortar copies settings, not programs`}
        paths={programs}
      />
    </Box>
  )
}

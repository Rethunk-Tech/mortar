import { useLingui } from '@lingui/react/macro'
import { Box, Button, FormControlLabel, Switch, Typography } from '@mui/material'
import { sourceLabel } from '../brand/sources/sourceLabel.ts'
import { formatNumber } from '../i18n/numberFormat.ts'
import { useNexusPageTarget } from '../mods/nexusPageTarget.ts'
import { profileById, useProfiles } from '../profiles/store.ts'
import { DialogFooter } from '../shell/dialog/AppDialog.tsx'
import { space } from '../theme/density.ts'
import type { ShownInfo } from './logic.ts'
import type { LeftOutGroup, LeftOutId } from './methods.ts'
import { ShareItem, SharePage, ShareRow, ShareRows } from './ShareRow.tsx'
import { offersFomod, type ShareInclude } from './shareDefaults.ts'
import { useLeftOutTitle } from './useLeftOutTitle.ts'
import type { ShareBuild } from './useShareBuild.ts'

const COUNT_PX = 28

const note = { fontSize: 'medium.fontSize', color: 'text.secondary' } as const

function Count({ label, count }: { label: string; count: number }) {
  return (
    <Box>
      <Typography sx={{ ...note, fontWeight: 600 }}>{label}</Typography>
      <Typography sx={{ fontSize: COUNT_PX, fontWeight: 700, lineHeight: 1.3 }}>
        {formatNumber(count)}
      </Typography>
    </Box>
  )
}

const paneSx = {
  display: 'flex',
  flexDirection: 'column',
  gap: space.pad,
  p: 3,
  minWidth: 0,
} as const

export function ChoosePage({
  built,
  groups,
  onGroup,
}: {
  built: ShareBuild
  groups: LeftOutGroup[]
  onGroup: (id: LeftOutId) => void
}) {
  const { t } = useLingui()
  const { info, include, setInclude, setView, profileId } = built
  const fomod = useProfiles((s) => offersFomod(profileById(profileId)(s)?.entries))
  const describe = useLeftOutTitle()
  const row = (key: keyof ShareInclude, label: string, limit?: string) => (
    <FormControlLabel
      key={key}
      labelPlacement="start"
      control={
        <Switch
          checked={include[key]}
          onChange={(_, on) => setInclude({ ...include, [key]: on })}
        />
      }
      label={
        <>
          {label}
          {limit ? (
            <Typography sx={{ fontSize: 'small.fontSize', color: 'text.secondary' }}>
              {limit}
            </Typography>
          ) : null}
        </>
      }
      sx={{
        minHeight: 44,
        justifyContent: 'space-between',
        // The dialog lines a control up on its left edge; these sit on the pane's right.
        '&&&&': { ml: 0, mr: '-8px' },
      }}
    />
  )
  return (
    <>
      <Box
        sx={{
          display: 'grid',
          gridTemplateColumns: 'minmax(0, 1fr) minmax(0, 1fr)',
          flex: 1,
          minHeight: 0,
          overflowY: 'auto',
        }}
      >
        <Box sx={paneSx}>
          <Box sx={{ display: 'flex', alignItems: 'flex-start', justifyContent: 'space-between' }}>
            <Count label={t`Included`} count={info.mods} />
            <Button
              variant="outlined"
              color="inherit"
              disabled={info.count === 0}
              onClick={() => setView('mods')}
            >
              {t`Show mods`}
            </Button>
          </Box>
          <Box sx={{ display: 'flex', flexDirection: 'column' }}>
            {row('disabledMods', t`Disabled mods`)}
            {fomod ? row('fomodChoices', t`FOMOD choices`) : null}
            {row('notes', t`Notes`)}
            {row('configFiles', t`Config files`, t`Files and paired computers only`)}
            {row('problemChoices', t`Problem choices`, t`Not in a link`)}
            {row('libraries', t`Libraries and supporting mods`)}
          </Box>
        </Box>
        <Box
          sx={{
            ...paneSx,
            borderLeft: '1px solid var(--mortar-hairline-muted)',
            bgcolor: 'var(--mortar-overlay-30)',
          }}
        >
          <Count label={t`Left out`} count={info.leftOut.reduce((n, o) => n + o.count, 0)} />
          {groups.length > 0 ? (
            <ShareRows label={t`Left out`}>
              {groups.map((group) => {
                const { title, hint } = describe(group)
                return (
                  <ShareRow
                    key={group.id}
                    title={title}
                    hint={hint}
                    opens={true}
                    onClick={() => onGroup(group.id)}
                  />
                )
              })}
            </ShareRows>
          ) : (
            <Typography sx={note}>{t`Every mod can go.`}</Typography>
          )}
        </Box>
      </Box>
      <DialogFooter>
        <Button variant="contained" onClick={() => setView('send')}>
          {t`Done`}
        </Button>
      </DialogFooter>
    </>
  )
}

export function LeftOutPage({ built, group }: { built: ShareBuild; group: LeftOutGroup }) {
  const { t } = useLingui()
  const { game, profileId } = built
  const describe = useLeftOutTitle()
  const { title, hint } = describe(group)
  const why = group.id === 'page' ? t`Mortar found no exact match for the installed version.` : hint
  return (
    <SharePage>
      <Typography sx={note}>{why}</Typography>
      <ShareRows label={title}>
        {group.rows.map((row) => (
          <ShareItem key={row.key ?? row.name} title={row.name}>
            {group.id === 'page' ? (
              <Button
                variant="outlined"
                color="inherit"
                sx={{ flexShrink: 0 }}
                onClick={() =>
                  useNexusPageTarget
                    .getState()
                    .show({ game, profileId, modKey: row.key ?? '', name: row.name })
                }
              >
                {t`Set page…`}
              </Button>
            ) : null}
          </ShareItem>
        ))}
      </ShareRows>
    </SharePage>
  )
}

const namesSx = {
  display: 'flex',
  flexWrap: 'wrap',
  gap: 0.75,
  fontSize: 'base.fontSize',
  '& > span': { px: space.gap, py: 0.5, borderRadius: '4px', bgcolor: 'var(--mortar-card-hover)' },
} as const

export function ModsPage({ info }: { info: ShownInfo }) {
  const { t } = useLingui()
  return (
    <SharePage>
      {info.groups.map((g) => {
        const { count } = g
        return (
          <Box key={g.source} sx={{ display: 'flex', flexDirection: 'column', gap: space.gap }}>
            <Typography sx={{ fontWeight: 600 }}>
              {t`${count} ${{ source: sourceLabel(g.source) }}`}
            </Typography>
            {/* Plain elements: a profile can hold a thousand of these. */}
            <Box sx={namesSx}>
              {g.mods.map((name) => (
                <span key={name}>{name}</span>
              ))}
            </Box>
          </Box>
        )
      })}
    </SharePage>
  )
}

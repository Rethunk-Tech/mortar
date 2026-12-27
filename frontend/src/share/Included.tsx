import { plural } from '@lingui/core/macro'
import { useLingui } from '@lingui/react/macro'
import { Box, Button, Chip, Typography } from '@mui/material'
import { TriangleAlert } from 'lucide-react'
import { useState } from 'react'
import { sourceLabel } from '../brand/sources/sourceLabel.ts'
import { modsLabel } from '../i18n/counts.ts'
import { useNexusPageTarget } from '../mods/nexusPageTarget.ts'
import { useCurrentGame } from '../nav/currentGame.ts'
import { profileById, useProfiles } from '../profiles/store.ts'
import { space } from '../theme/density.ts'
import { IncludeOptions } from './IncludeOptions.tsx'
import type { ShownInfo } from './logic.ts'
import { type IncludeTarget, includedKeys, leftOutCounts } from './methods.ts'
import { offersFomod, type ShareInclude } from './shareDefaults.ts'
import { useShareDialog } from './store.ts'

const SHOWN_NAMES = 30

function ModNames({ info }: { info: ShownInfo }) {
  const { t } = useLingui()
  const names = info.groups.flatMap((g) =>
    g.mods.map((name) => ({ key: `${g.source}-${name}`, name, source: g.source })),
  )
  const shown = names.slice(0, SHOWN_NAMES)
  return (
    <Box sx={{ display: 'flex', flexDirection: 'column', gap: space.gap }}>
      <Box sx={{ display: 'flex', flexWrap: 'wrap', gap: 0.75 }}>
        {info.groups.map((g) => {
          const { count } = g
          return (
            <Chip
              key={g.source}
              size="small"
              label={t`${count} ${{ source: sourceLabel(g.source) }}`}
              sx={{ bgcolor: 'var(--mortar-hairline-muted)', fontSize: 'small.fontSize' }}
            />
          )
        })}
      </Box>
      <Box sx={{ display: 'flex', flexWrap: 'wrap', gap: 0.75 }}>
        {shown.map((m) => (
          <Box
            key={m.key}
            component="span"
            sx={{
              px: space.gap,
              py: 0.5,
              borderRadius: '4px',
              bgcolor: 'var(--mortar-card-hover)',
              fontSize: 'base.fontSize',
              whiteSpace: 'nowrap',
            }}
          >
            {m.name}
          </Box>
        ))}
        {names.length > shown.length ? (
          <Box
            component="span"
            sx={{ px: space.gap, py: 0.5, fontSize: 'base.fontSize', color: 'text.secondary' }}
          >
            {t`and ${{ count: names.length - shown.length }} more`}
          </Box>
        ) : null}
      </Box>
    </Box>
  )
}

// Each mod the share leaves out, why, and the way to name its page where that would let it in.
function LeftOutRows({ rows }: { rows: ShownInfo['leftOut'] }) {
  const { t } = useLingui()
  const game = useCurrentGame()
  const profileId = useShareDialog((s) => s.profileId)
  const profile = useProfiles(profileById(profileId))
  const onNexus = useProfiles((s) => s.game?.sources?.includes('nexus') === true)
  const canSetPage = (key: string | undefined) => {
    const kind = profile?.entries?.find((e) => e.key === key)?.source.kind
    return onNexus && (kind === 'local' || kind === 'nexus')
  }
  const reason = (id: string) => {
    switch (id) {
      case 'local':
        return t`Added from an archive, so it only exists on this computer.`
      case 'file':
        return t`Its ${{ source: sourceLabel('nexus') }} file is not known. No file on its page has exactly the installed version.`
      case 'off':
        return t`Disabled in this profile`
      case 'option':
        return t`Left to the other person's Mortar to bring, with the options above.`
      case 'dev':
        return t`A test helper Develop added; it stays on this computer.`
      default:
        return t`Its source is not known.`
    }
  }
  const link = { minWidth: 0, p: 0, fontSize: 'base.fontSize', flexShrink: 0 }
  return (
    <Box sx={{ display: 'flex', flexDirection: 'column', gap: 0.75 }}>
      {rows.map((o) => (
        <Box
          key={`${o.name}-${o.reason}`}
          sx={{
            display: 'flex',
            alignItems: 'center',
            gap: space.gap,
            fontSize: 'base.fontSize',
          }}
        >
          <Box
            component="span"
            sx={{
              px: space.gap,
              py: '2px',
              borderRadius: '4px',
              bgcolor: 'var(--mortar-overlay-30)',
            }}
          >
            {o.name}
          </Box>
          <Box component="span" sx={{ color: 'text.secondary' }}>
            {reason(o.reason)}
          </Box>
          {canSetPage(o.key) ? (
            <Button
              variant="text"
              sx={link}
              onClick={() =>
                useNexusPageTarget
                  .getState()
                  .show({ game, profileId, modKey: o.key ?? '', name: o.name })
              }
            >
              {t`Set page…`}
            </Button>
          ) : null}
        </Box>
      ))}
    </Box>
  )
}

// What the share holds, the settings behind it (Change), and the mods it leaves out (Which?).
export function Included({
  info,
  include,
  onInclude,
  target,
  total,
}: {
  info: ShownInfo
  include: ShareInclude
  onInclude: (next: ShareInclude) => void
  target: IncludeTarget
  // The profile's mod count, as the title bar shows it.
  total: number
}) {
  const finding = useShareDialog((s) => s.finding)
  const { t, i18n } = useLingui()
  const file = target !== 'link'
  const [changing, setChanging] = useState(false)
  const [which, setWhich] = useState(false)
  const [showMods, setShowMods] = useState(false)
  const profileId = useShareDialog((s) => s.profileId)
  const profile = useProfiles(profileById(profileId))
  const fomod = offersFomod(profile?.entries)
  const labels = {
    notes: (file ? t`Notes` : t`Mod notes`).toLocaleLowerCase(i18n.locale),
    fomodChoices: t`FOMOD choices`,
    configFiles: t`Config files`.toLocaleLowerCase(i18n.locale),
    disabledMods: '',
    problemChoices: t`Problem choices`.toLocaleLowerCase(i18n.locale),
    libraries: '',
  }
  // A paired computer copies archives added from disk, so those travel with the share and are not left out there;
  // every other target leaves them behind, and they are what Which? lists first.
  const paired = target === 'paired'
  const shownLeftOut = paired ? info.leftOut.filter((o) => o.reason !== 'local') : info.leftOut
  const all = leftOutCounts(info.leftOut)
  const { local, other } = paired ? { local: 0, other: all.other } : all
  // The service counts carried mods as the profile's own mod count does, so included plus left out accounts for
  // every mod the profile holds.
  const shared = info.mods + (paired ? all.local : 0)
  const count = total
  const mods = shared < total ? t`${shared} of ${total} mods` : modsLabel(count)
  // Every share carries these with its mods, whatever the options.
  const carried = [
    (profile?.entries ?? []).some((e) => e.pinned) ? t`pins` : '',
    (profile?.groups ?? []).length > 0 ? t`groups` : '',
    t`install reasons`,
  ].filter(Boolean)
  const line = [
    mods,
    ...includedKeys(include, { target, fomod }).map((k) => labels[k]),
    ...carried,
  ].join(' · ')
  const archive = file
    ? t`${plural({ count: local }, { one: '# mod you added from an archive', other: '# mods you added from archives' })} cannot go in the file`
    : t`${plural({ count: local }, { one: '# mod you added from an archive', other: '# mods you added from archives' })} cannot be linked`
  const rest = plural(
    { count: other },
    { one: '# more mod is left out', other: '# more mods are left out' },
  )
  const warning = [
    local > 0 ? archive : '',
    other > 0 ? rest : '',
    finding ? t`looking for their pages…` : '',
  ]
    .filter(Boolean)
    .join(' · ')
  const link = { minWidth: 0, p: 0, ml: 1, fontSize: 'medium.fontSize' }
  return (
    <Box sx={{ display: 'flex', flexDirection: 'column', gap: space.gap }}>
      <Typography sx={{ fontWeight: 600 }}>{t`Included`}</Typography>
      <Box sx={{ display: 'flex', alignItems: 'center' }}>
        <Typography sx={{ fontSize: 'medium.fontSize' }}>{line}</Typography>
        <Button
          variant="text"
          sx={link}
          aria-expanded={changing}
          onClick={() => setChanging(!changing)}
        >
          {t`Change`}
        </Button>
        <Button
          variant="text"
          sx={link}
          aria-expanded={showMods}
          onClick={() => setShowMods(!showMods)}
        >
          {t`Show mods`}
        </Button>
      </Box>
      {showMods ? <ModNames info={info} /> : null}
      {changing ? <IncludeOptions value={include} onChange={onInclude} target={target} /> : null}
      {shownLeftOut.length > 0 ? (
        <Box sx={{ display: 'flex', alignItems: 'center', gap: space.gap }}>
          <Box sx={{ display: 'flex', color: 'warning.main' }}>
            <TriangleAlert size={16} />
          </Box>
          <Typography sx={{ fontSize: 'medium.fontSize' }}>{warning}</Typography>
          <Button variant="text" sx={link} aria-expanded={which} onClick={() => setWhich(!which)}>
            {t`Which?`}
          </Button>
        </Box>
      ) : null}
      {which ? <LeftOutRows rows={shownLeftOut} /> : null}
    </Box>
  )
}

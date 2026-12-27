import { plural } from '@lingui/core/macro'
import { useLingui } from '@lingui/react/macro'
import { Box, Button, Typography } from '@mui/material'
import { Check, Ellipsis, File, Link2, Monitor } from 'lucide-react'
import type { ReactNode } from 'react'
import { ShowExported } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/sharesvc/service.ts'
import { sourceLabel } from '../brand/sources/sourceLabel.ts'
import { modsLabel } from '../i18n/counts.ts'
import { formatNumber } from '../i18n/numberFormat.ts'
import { baseName } from '../shell/baseName.ts'
import { DialogFooter } from '../shell/dialog/AppDialog.tsx'
import { space } from '../theme/density.ts'
import { reportUnexpected } from '../toasts/report.ts'
import { copyText } from './copyText.ts'
import { HostedLink } from './HostedLink.tsx'
import { SharePage, ShareRow, ShareRows } from './ShareRow.tsx'
import { useShareDialog } from './store.ts'
import type { ShareBuild } from './useShareBuild.ts'

const ICON = 24
const DONE_ICON = 44

const note = { fontSize: 'medium.fontSize', color: 'text.secondary' } as const

// The profile's own count: every mod is either in the share or named as left out.
const totalMods = ({ info }: ShareBuild) =>
  info.mods + info.leftOut.reduce((n, o) => n + o.count, 0)

export function SendPage({ built }: { built: ShareBuild }) {
  const { t } = useLingui()
  const { info, keys, setView, saveFile, saving } = built
  const finding = useShareDialog((s) => s.finding)
  const nothing = info.count === 0 && info.leftOut.length === 0
  const whole = keys.length === 0
  const shared = formatNumber(info.mods)
  const total = formatNumber(totalMods(built))
  const linkHint = () => {
    if (info.tooLarge) {
      return t`This profile is too large for a link`
    }
    return info.count === 0 ? t`No mods a link can name` : t`Paste it in a chat`
  }
  return (
    <SharePage
      footer={
        <DialogFooter
          aside={
            <Typography component="span" role="status" sx={note}>
              {finding ? t`Looking up missing mods…` : t`${shared} of ${total} mods included`}
            </Typography>
          }
        >
          <Button variant="outlined" color="inherit" onClick={() => setView('choose')}>
            {t`Choose what to include`}
          </Button>
        </DialogFooter>
      }
    >
      {nothing ? (
        <Typography role="status" sx={{ fontSize: 'medium.fontSize', color: 'warning.light' }}>
          {t`There are no mods to share.`}
        </Typography>
      ) : null}
      <ShareRows label={t`Where to share`}>
        <ShareRow
          icon={<Monitor size={ICON} />}
          title={t`Send to a computer`}
          hint={whole ? t`On your network` : t`Sends whole profiles only`}
          opens={true}
          disabled={nothing || !whole}
          onClick={() => setView('nearby')}
        />
        <ShareRow
          icon={<File size={ICON} />}
          title={t`Save a file`}
          hint={t`Attach or upload it anywhere`}
          disabled={nothing || finding || saving}
          onClick={saveFile}
        />
        <ShareRow
          icon={<Link2 size={ICON} />}
          title={t`Copy link`}
          hint={linkHint()}
          disabled={finding || info.count === 0 || info.tooLarge}
          onClick={() => copyText(info.web, t`Link copied`, () => setView('linked'))}
        />
        <ShareRow
          icon={<Ellipsis size={ICON} />}
          title={t`More ways to share`}
          hint={t`Message, mod list and other sites`}
          opens={true}
          disabled={nothing}
          onClick={() => setView('more')}
        />
      </ShareRows>
    </SharePage>
  )
}

function Done({ title, text, children }: { title: string; text?: string; children?: ReactNode }) {
  return (
    <SharePage>
      <Box
        role="status"
        sx={{
          display: 'flex',
          flexDirection: 'column',
          alignItems: 'center',
          textAlign: 'center',
          gap: space.pad,
          py: space.pad,
        }}
      >
        <Box sx={{ display: 'flex', color: 'success.main' }}>
          <Check size={DONE_ICON} />
        </Box>
        <Box>
          <Typography sx={{ fontSize: 'lead.fontSize', fontWeight: 600 }}>{title}</Typography>
          {text ? <Typography sx={{ ...note, wordBreak: 'break-word' }}>{text}</Typography> : null}
        </Box>
        {children}
      </Box>
    </SharePage>
  )
}

export function SentPage({ to }: { to: { name: string; paired: boolean } }) {
  const { t } = useLingui()
  const { name } = to
  return (
    <Done
      title={t`Sent to ${name}`}
      text={
        to.paired
          ? t`It copies the mods from this computer, so keep Mortar open.`
          : t`It downloads each mod from its own site.`
      }
    />
  )
}

export function SavedPage({ built }: { built: ShareBuild }) {
  const { t } = useLingui()
  const { saved, info } = built
  const skipped = saved?.skipped ?? []
  return (
    <Done
      title={t`File saved`}
      text={[baseName(saved?.path ?? ''), modsLabel(info.mods)].join(' · ')}
    >
      <Button
        variant="outlined"
        color="inherit"
        onClick={() => ShowExported().catch(reportUnexpected)}
      >
        {t`Show in folder`}
      </Button>
      {skipped.length > 0 ? (
        <Box sx={{ alignSelf: 'stretch', textAlign: 'left' }}>
          <Typography sx={{ fontSize: 'base.fontSize', fontWeight: 600 }}>
            {t`${plural({ count: skipped.length }, { one: '# settings file was', other: '# settings files were' })} left out (too large or an unusual name):`}
          </Typography>
          <Box component="ul" sx={{ m: 0, pl: space.pad, ...note, wordBreak: 'break-all' }}>
            {skipped.map((p) => (
              <li key={p}>{p}</li>
            ))}
          </Box>
        </Box>
      ) : null}
    </Done>
  )
}

export function CopiedPage({ built }: { built: ShareBuild }) {
  const { t } = useLingui()
  const { info, view, saveFile, saving, game, profileId, keys, include } = built
  const long = info.length > info.limit
  return (
    <Done
      title={view === 'messaged' ? t`Message copied` : t`Link copied`}
      text={
        long
          ? t`Too long for one ${{ app: sourceLabel('discord') }} message. A file works better at this size.`
          : t`It names each mod and where it comes from. The files stay here.`
      }
    >
      {long ? (
        <Button variant="outlined" color="inherit" disabled={saving} onClick={saveFile}>
          {t`Save a file instead`}
        </Button>
      ) : null}
      <HostedLink game={game} profileId={profileId} keys={keys} include={include} info={info} />
    </Done>
  )
}

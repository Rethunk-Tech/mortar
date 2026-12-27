import { useLingui } from '@lingui/react/macro'
import { Box, Button, CircularProgress, Typography } from '@mui/material'
import { CircleAlert, CircleCheck, Clock, Rocket } from 'lucide-react'
import { type ReactNode, useCallback, useEffect, useRef, useState } from 'react'
import type { UploadSite } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/devsvc/models.ts'
import { sentence } from '../i18n/sentence.ts'
import { AppDialog, DialogFooter, ToneIcon } from '../shell/dialog/AppDialog.tsx'
import { PageLinkButton } from '../shell/PageLinkButton.tsx'
import { space } from '../theme/density.ts'
import { errorDetails } from '../toasts/errorKind.ts'
import { reportError } from '../toasts/report.ts'
import { packProject } from './builds.ts'
import { siteLabel, uploadResult } from './uploadSites.ts'

type State =
  | { kind: 'skipped'; reason: string }
  | { kind: 'waiting' }
  | { kind: 'uploading' }
  | { kind: 'done'; url: string }
  | { kind: 'failed'; error: string }

const ICONS: Record<State['kind'], ReactNode> = {
  skipped: <Clock size={18} />,
  waiting: <Clock size={18} />,
  uploading: <CircularProgress size={16} />,
  done: <CircleCheck size={18} />,
  failed: <CircleAlert size={18} />,
}

const ICON_COLOR: Partial<Record<State['kind'], string>> = {
  done: 'success.main',
  failed: 'error.light',
}

/** One site's name over how its upload went, with what to do next at the row's end. */
function SiteResult({
  site,
  state,
  running,
  onRetry,
}: {
  site: string
  state: State
  running: boolean
  onRetry: () => void
}) {
  const { t } = useLingui()
  const status = () => {
    switch (state.kind) {
      case 'skipped':
        return t`Skipped: ${{ reason: state.reason }}`
      case 'waiting':
        return t`Waiting`
      case 'uploading':
        return t`Uploading…`
      case 'done':
        return t`Done`
      default:
        return sentence(state.error)
    }
  }
  return (
    <Box component="li" sx={{ display: 'flex', alignItems: 'center', gap: 1.5, minHeight: 48 }}>
      <Box
        sx={{
          width: 20,
          display: 'grid',
          placeItems: 'center',
          color: ICON_COLOR[state.kind] ?? 'text.secondary',
        }}
      >
        {ICONS[state.kind]}
      </Box>
      <Box sx={{ flex: 1, minWidth: 0 }}>
        <Typography sx={{ fontWeight: 600 }}>{siteLabel(site)}</Typography>
        <Typography
          sx={{
            fontSize: 'base.fontSize',
            color: state.kind === 'failed' ? 'error.light' : 'text.secondary',
            overflowWrap: 'anywhere',
          }}
        >
          {status()}
        </Typography>
      </Box>
      {state.kind === 'done' && state.url ? (
        <PageLinkButton url={state.url}>{t`Open page`}</PageLinkButton>
      ) : null}
      {state.kind === 'failed' ? (
        <Button variant="outlined" size="small" disabled={running} onClick={onRetry}>
          {t`Retry`}
        </Button>
      ) : null}
    </Box>
  )
}

/** Packs the project once, then uploads to each ready site in turn and lists every site's state. The sites run one
 * after another: each upload reads the same package file, and a log that fills in order is easier to follow than four
 * bars racing. One failure never stops the others, and a failed site has its own Retry. */
export function ReleaseEverywhere({
  game,
  dir,
  name,
  version,
  sites,
  onClose,
}: {
  game: string
  dir: string
  name: string
  version: string
  sites: UploadSite[]
  onClose: () => void
}) {
  const { t } = useLingui()
  const reason = (s: UploadSite) => {
    if (s.id === 'github') {
      return t`Not signed in with the gh CLI`
    }
    if (s.id === 'nexus') {
      return t`Not signed in`
    }
    return t`No credentials yet`
  }
  const [states, setStates] = useState<Record<string, State>>(() =>
    Object.fromEntries(
      sites.map((s) => [
        s.id,
        s.ready
          ? { kind: 'waiting' }
          : { kind: 'skipped', reason: s.configured ? reason(s) : t`Not set up for this project` },
      ]),
    ),
  )
  const [packing, setPacking] = useState(true)
  const [packFailed, setPackFailed] = useState(false)
  const started = useRef<boolean | null>(null)
  const send = useCallback(
    async (id: string) => {
      const set = (state: State) => setStates((m) => ({ ...m, [id]: state }))
      set({ kind: 'uploading' })
      try {
        set({ kind: 'done', url: await uploadResult(id, { game, dir, version }) })
      } catch (e) {
        set({ kind: 'failed', error: errorDetails(e) })
      }
    },
    [game, dir, version],
  )
  useEffect(() => {
    if (started.current) {
      return
    }
    started.current = true
    ;(async () => {
      const pack = await packProject(game, dir)
      setPacking(false)
      // The project card shows why a package was refused.
      if (!pack?.zip || (pack.issues ?? []).length > 0) {
        setPackFailed(true)
        return
      }
      for (const s of sites.filter((x) => x.ready)) {
        await send(s.id)
      }
    })().catch(reportError(t`Could not release the mod`))
  }, [game, dir, sites, send, t])
  const running = packing || Object.values(states).some((s) => s.kind === 'uploading')
  return (
    <AppDialog
      open={true}
      onClose={onClose}
      title={t`Release ${{ name }} ${{ version }}`}
      icon={
        <ToneIcon tone="neutral">
          <Rocket size={22} />
        </ToneIcon>
      }
      size="sm"
      footer={
        <DialogFooter>
          <Button variant="contained" onClick={onClose} disabled={running}>
            {t`Close`}
          </Button>
        </DialogFooter>
      }
    >
      <Box sx={{ display: 'flex', flexDirection: 'column', gap: space.gap }}>
        {packing ? (
          <Typography color="text.secondary">{t`Building the package…`}</Typography>
        ) : null}
        {packFailed ? (
          <Typography color="error">{t`The package was refused. The project card says why.`}</Typography>
        ) : null}
        <Box component="ul" sx={{ m: 0, p: 0, listStyle: 'none', display: 'grid', gap: space.gap }}>
          {sites.map((s) => {
            const state = states[s.id]
            return state ? (
              <SiteResult
                key={s.id}
                site={s.id}
                state={state}
                running={running}
                onRetry={() => send(s.id).catch(reportError(t`Could not upload`))}
              />
            ) : null
          })}
        </Box>
      </Box>
    </AppDialog>
  )
}

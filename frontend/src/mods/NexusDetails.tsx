import { useLingui } from '@lingui/react/macro'
import { Box, Chip, Link, Typography } from '@mui/material'
import { TriangleAlert } from 'lucide-react'
import type { ReactNode } from 'react'
import type { Details } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/nexussvc/models.ts'
import type { Mod } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/models.ts'
import { sourceLabel } from '../brand/sources/sourceLabel.ts'
import { formatKb } from '../i18n/bytes.ts'
import { formatWhen } from '../i18n/formatWhen.ts'
import { lowerFirst } from '../i18n/lowerFirst.ts'
import { useProfiles } from '../profiles/store.ts'
import { useNexus } from '../settings/nexus.ts'
import { Fold } from '../shell/Fold.tsx'
import { LoadingRow } from '../shell/LoadingRow.tsx'
import { space } from '../theme/density.ts'
import { type Block, parseBBCode, safeUrl } from './bbcode.ts'
import { DependencyChips } from './DependencyChips.tsx'
import { nexusDependencies } from './dependencies.ts'
import { openPage } from './menu.ts'
import { NewSinceLooked } from './NewSince.tsx'
import { NexusAccountActions } from './NexusAccountActions.tsx'
import {
  changelogIsNewSinceLooked,
  fileIsNewSinceLooked,
  useLookedSnapshot,
  useNexusEntry,
} from './nexusDetails.ts'
import { currentFiles, formatCount, isNewer, recentChangelogs } from './nexusFormat.ts'
import { goneCaption, nexusPageMark } from './nexusMark.ts'
import { heading } from './paper.ts'
import { Translatable } from './Translatable.tsx'

const text = { fontSize: 'base.fontSize' } as const
const muted = { fontSize: 'small.fontSize', color: 'text.secondary' } as const
const noWrap = { whiteSpace: 'nowrap' } as const
const FILES_SHOWN = 5
const PANEL_COLUMNS = 2
const WIDE_COLUMNS = 3
const BOLD = 700

function Rich({ blocks }: { blocks: Block[] }) {
  return blocks.map((b) => (
    <Typography
      key={b.id}
      component="div"
      sx={{
        ...text,
        fontWeight: b.kind === 'heading' ? BOLD : undefined,
        mt: b.kind === 'heading' ? 1 : 0,
        pl: b.kind === 'item' ? 2 : 0,
        overflowWrap: 'anywhere',
      }}
    >
      {b.kind === 'item' ? '• ' : null}
      {b.runs.map((r) =>
        r.href ? (
          <Link
            key={r.id}
            component="button"
            onClick={() => (r.href ? openPage(r.href) : undefined)}
            sx={{ ...text, verticalAlign: 'baseline', textAlign: 'left' }}
          >
            {r.text}
          </Link>
        ) : (
          <Box
            key={r.id}
            component="span"
            sx={{
              fontWeight: r.bold ? BOLD : undefined,
              fontStyle: r.italic ? 'italic' : undefined,
            }}
          >
            {r.text}
          </Box>
        ),
      )}
    </Typography>
  ))
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <Box sx={{ minWidth: 0 }}>
      <Typography sx={muted}>{label}</Typography>
      <Typography component="div" noWrap={true} sx={text}>
        {children}
      </Typography>
    </Box>
  )
}

// `inPanel` shares the sidebar with the mod's own fields block, which already gives the latest version, the category
// under the player's label, the downloads and the update date; there this adds only what that block leaves out.
function Facts({
  details,
  mod,
  columns,
  inPanel,
}: {
  details: Details
  mod: Mod
  columns: number
  inPanel: boolean
}) {
  const { t, i18n } = useLingui()
  const { page, category } = details
  const uploader = safeUrl(page.uploaderUrl)
  const newer = isNewer(page.version, mod.version)
  const unique = t`${{ unique: formatCount(page.uniqueDownloads, i18n.locale) }} unique`
  return (
    <Box
      sx={{
        display: 'grid',
        gridTemplateColumns: `repeat(${columns}, minmax(0, 1fr))`,
        gap: space.gap,
      }}
    >
      {inPanel ? null : (
        <Fact label={t`Latest on ${{ source: sourceLabel('nexus') }}`}>
          <Box component="span" sx={{ color: newer ? 'primary.main' : undefined }}>
            {page.version || '—'}
          </Box>
        </Fact>
      )}
      {inPanel ? null : <Fact label={t`Category`}>{category || '—'}</Fact>}
      <Fact label={t`Uploaded by`}>
        {uploader ? (
          <Link component="button" onClick={() => openPage(uploader)} sx={text}>
            {page.uploadedBy}
          </Link>
        ) : (
          page.uploadedBy || '—'
        )}
      </Fact>
      {inPanel ? null : (
        <Fact label={t`Endorsements`}>{formatCount(page.endorsements, i18n.locale)}</Fact>
      )}
      <Fact label={t`Downloads`}>
        {inPanel ? unique : [formatCount(page.downloads, i18n.locale), unique].join(' · ')}
      </Fact>
      <Fact label={inPanel ? t`Created` : [t`Created`, lowerFirst(t`Updated`)].join(' · ')}>
        {inPanel
          ? formatWhen(page.created) || '—'
          : `${formatWhen(page.created) || '—'} · ${formatWhen(page.updated) || '—'}`}
      </Fact>
    </Box>
  )
}

function Files({
  details,
  fileId,
  looked,
}: {
  details: Details
  fileId: number
  looked: { newestFileUnix: number; newestChange: string } | undefined
}) {
  const { t } = useLingui()
  const files = currentFiles(details.files ?? [], fileId)
  const installed = files[0]?.fileId === fileId ? files[0] : undefined
  const others = installed ? files.slice(1) : files
  const line = (f: (typeof files)[number]) =>
    [f.version, formatKb(f.sizeKb), formatWhen(f.uploaded)].filter(Boolean).join(' · ')
  return (
    <>
      {installed ? (
        <Box sx={{ display: 'flex', flexDirection: 'column', gap: 0.25 }}>
          <Typography sx={heading}>{t`Installed file`}</Typography>
          <Box sx={{ display: 'flex', gap: space.gap, alignItems: 'baseline', flexWrap: 'wrap' }}>
            <Typography sx={{ ...text, overflowWrap: 'anywhere' }}>
              {installed.name || installed.fileName}
            </Typography>
            <NewSinceLooked show={fileIsNewSinceLooked(installed.uploaded, looked)} />
          </Box>
          <Typography sx={muted}>{line(installed)}</Typography>
          {installed.description ? (
            <Box sx={{ color: 'text.secondary' }}>
              <Rich blocks={parseBBCode(installed.description)} />
            </Box>
          ) : null}
        </Box>
      ) : null}
      {others.length > 0 ? (
        <Fold
          title={t`Current files on ${{ source: sourceLabel('nexus') }} (${{ count: others.length }})`}
        >
          {others.slice(0, FILES_SHOWN).map((f) => (
            <Box key={f.fileId} sx={{ display: 'flex', gap: space.gap, alignItems: 'baseline' }}>
              <Typography
                noWrap={true}
                title={f.name || f.fileName}
                sx={{ ...text, flex: 1, minWidth: 0 }}
              >
                {f.name || f.fileName}
              </Typography>
              <NewSinceLooked show={fileIsNewSinceLooked(f.uploaded, looked)} />
              <Typography sx={{ ...muted, ...noWrap }}>{line(f)}</Typography>
            </Box>
          ))}
          {others.length > FILES_SHOWN ? (
            <Typography
              sx={muted}
            >{t`And ${{ count: others.length - FILES_SHOWN }} more on the ${{ source: sourceLabel('nexus') }} page`}</Typography>
          ) : null}
        </Fold>
      ) : null}
    </>
  )
}

function Loaded({
  details,
  mod,
  fileId,
  modId,
  inPanel,
}: {
  details: Details
  mod: Mod
  fileId: number
  modId: number
  inPanel: boolean
}) {
  const { t } = useLingui()
  const { page } = details
  const logs = details.changelogs ?? []
  const game = useProfiles((s) => s.game?.id ?? '')
  const looked = useLookedSnapshot(game, modId, details)
  return (
    <Box sx={{ display: 'flex', flexDirection: 'column', gap: space.gap }}>
      {page.adult ||
      nexusPageMark(page.status, page.available, page.updated, page.created).kind !== '' ? (
        <Box sx={{ display: 'flex', gap: space.gap, flexWrap: 'wrap' }}>
          {page.adult ? (
            <Chip size="small" color="warning" variant="outlined" label={t`Adult content`} />
          ) : null}
          {(() => {
            const mark = nexusPageMark(page.status, page.available, page.updated, page.created)
            const labelled = goneCaption(mark, {
              hidden: t`Hidden on ${{ source: sourceLabel('nexus') }}`,
              removed: t`Removed from ${{ source: sourceLabel('nexus') }}`,
            })
            if (labelled === '') {
              return null
            }
            return (
              <Chip
                size="small"
                color="warning"
                variant="outlined"
                icon={<TriangleAlert size={14} aria-hidden={true} />}
                label={labelled}
              />
            )
          })()}
        </Box>
      ) : null}
      {page.summary && !inPanel ? (
        <Typography sx={{ ...text, color: 'text.secondary' }}>{page.summary}</Typography>
      ) : null}
      <Facts
        details={details}
        mod={mod}
        columns={inPanel ? PANEL_COLUMNS : WIDE_COLUMNS}
        inPanel={inPanel}
      />
      <NexusAccountActions modId={modId} version={mod.version} endorsement={page.endorsement} />
      {(page.requirements ?? []).length > 0 ? (
        <Box sx={{ display: 'flex', flexDirection: 'column', gap: 0.5 }}>
          <Typography sx={heading}>{t`Dependencies`}</Typography>
          <DependencyChips deps={nexusDependencies(page.requirements)} />
        </Box>
      ) : null}
      <Files details={details} fileId={fileId} looked={looked} />
      {logs.length > 0 ? (
        <Fold title={t`Changelog on ${{ source: sourceLabel('nexus') }}`}>
          {recentChangelogs(logs).map((c) => (
            <Box key={c.version} sx={{ display: 'flex', flexDirection: 'column', gap: 0.25 }}>
              <Box sx={{ display: 'flex', gap: space.gap, alignItems: 'baseline' }}>
                <Typography sx={{ ...text, fontWeight: BOLD }}>{c.version}</Typography>
                <NewSinceLooked show={changelogIsNewSinceLooked(c.version, looked)} />
              </Box>
              <Typography
                sx={{ ...text, pl: space.pad, whiteSpace: 'pre-line', overflowWrap: 'anywhere' }}
              >
                {(c.notes ?? []).map((n) => `• ${n}`).join('\n')}
              </Typography>
            </Box>
          ))}
        </Fold>
      ) : null}
      {page.description ? (
        <Fold title={t`Description`}>
          <Translatable source={page.description}>
            {(copy) => <Rich blocks={parseBBCode(copy)} />}
          </Translatable>
        </Fold>
      ) : null}
    </Box>
  )
}

// What Nexus says about a Nexus-installed mod: served from Mortar's cache, which refreshes once a day while signed in.
// `inPanel` is the narrow details panel, which already shows the page's summary.
export function NexusDetails({
  mod,
  modId,
  fileId,
  inPanel = false,
}: {
  mod: Mod
  modId: number
  fileId: number
  inPanel?: boolean
}) {
  const { t } = useLingui()
  const signedIn = useNexus((s) => s.signedIn)
  const game = useProfiles((s) => s.game?.id ?? '')
  const entry = useNexusEntry(game, modId)
  if (entry?.details) {
    return (
      <Loaded
        key={modId}
        details={entry.details}
        mod={mod}
        fileId={fileId}
        modId={modId}
        inPanel={inPanel}
      />
    )
  }
  if (!entry || (signedIn && !entry.error)) {
    return <LoadingRow>{t`Reading the ${{ source: sourceLabel('nexus') }} page…`}</LoadingRow>
  }
  return (
    <Typography sx={muted} title={entry.error?.details}>
      {signedIn
        ? t`Could not read the ${{ source: sourceLabel('nexus') }} page: ${{ error: entry.error?.message ?? '' }}`
        : t`Sign in to ${{ source: sourceLabel('nexus') }} in Settings to see more from this mod's page.`}
    </Typography>
  )
}

export { Rich }

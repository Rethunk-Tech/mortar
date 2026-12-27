import { msg, plural } from '@lingui/core/macro'
import { useLingui } from '@lingui/react/macro'
import { Eye, List, MessageSquare, Package, Save, Share2 } from 'lucide-react'
import { useState } from 'react'
import {
  ExportCode,
  ExportR2zDialog,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/packsvc/service.ts'
import {
  ExportCollection,
  ShowExported,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/sharesvc/service.ts'
import { R2MODMAN } from '../brand/productNames.ts'
import { SourceLogo } from '../brand/sources/SourceLogo.tsx'
import { sourceLabel } from '../brand/sources/sourceLabel.ts'
import { useGameName } from '../games/info.ts'
import { i18n } from '../i18n/index.ts'
import { listNames } from '../i18n/list.ts'
import { useProfiles } from '../profiles/store.ts'
import { ConfirmationDialog } from '../shell/dialog/ConfirmationDialog.tsx'
import { reportError, reportUnexpected } from '../toasts/report.ts'
import { useToasts } from '../toasts/store.ts'
import { usePending } from '../toasts/usePending.ts'
import { copyText } from './copyText.ts'
import type { ShownInfo } from './logic.ts'
import { ModpackDialog } from './ModpackDialog.tsx'
import { PreviewDialog } from './PreviewDialog.tsx'
import { SharePage, ShareRow, ShareRows } from './ShareRow.tsx'
import { useShareDialog } from './store.ts'
import type { ShareBuild } from './useShareBuild.ts'

const ICON = 24
const NEXUS = 'nexus'

function shareMessage(info: ShownInfo, gameName: string): string {
  const count = info.mods
  return i18n._(
    msg`Try my Mortar profile "${{ name: info.name }}" for ${{ game: gameName }} (${plural({ count }, { one: '# mod', other: '# mods' })}): ${{ web: info.web }}`,
  )
}

type SiteRow = { game: string; profileId: string; blocked: string }

function NexusRow({ game, profileId, blocked }: SiteRow) {
  const { t } = useLingui()
  const exportDraft = async () => {
    const r = await ExportCollection(game, profileId)
    if (!r.path) {
      return
    }
    const skipped = r.skipped ?? []
    const next = t`${{ source: sourceLabel('nexus') }} expects a 7z. Repack collection.zip as a 7z with 7-Zip before uploading.`
    const unverified = r.unverified ?? []
    const lines = [next]
    if (skipped.length > 0) {
      lines.push(t`Left out: ${{ names: listNames(skipped, skipped.length) }}`)
    }
    if (unverified.length > 0) {
      lines.push(
        t`Saved without a checksum or size, because ${{ source: sourceLabel('nexus') }} could not be asked: ${{ names: listNames(unverified, unverified.length) }}`,
      )
    }
    useToasts.getState().push({
      kind: lines.length > 1 ? 'warning' : 'success',
      title: t`Collection draft saved`,
      body: lines.join('\n'),
      action: {
        label: t`Show file`,
        run: () => ShowExported().catch(reportUnexpected),
      },
    })
  }
  return (
    <ShareRow
      icon={<SourceLogo id={NEXUS} size={ICON} />}
      title={t`${{ source: sourceLabel('nexus') }} collection`}
      hint={blocked || t`Saves a draft to finish and upload there`}
      disabled={blocked !== ''}
      onClick={() => {
        exportDraft().catch(reportError(t`Could not export the collection draft`))
      }}
    />
  )
}

function ThunderstoreRows({ game, profileId, blocked }: SiteRow) {
  const { t } = useLingui()
  const [asking, setAsking] = useState(false)
  const [packing, setPacking] = useState(false)
  const [publishing, runPublish] = usePending()
  const publish = () =>
    runPublish(
      async () => {
        try {
          const code = await ExportCode(game, profileId, true)
          useToasts.getState().push({
            kind: 'success',
            title: t`Code published`,
            body: code,
            action: { label: t`Copy code`, run: () => copyText(code, t`Code copied`) },
          })
        } finally {
          setAsking(false)
        }
      },
      { errorTitle: t`Could not publish the code` },
    )
  const saveR2z = async () => {
    const path = await ExportR2zDialog(game, profileId)
    if (!path) {
      return
    }
    useToasts.getState().push({
      kind: 'success',
      title: t`Saved .r2z`,
      body: path,
    })
  }
  return (
    <>
      <ShareRow
        icon={<Share2 size={ICON} />}
        title={t`${{ manager: R2MODMAN }} code`}
        hint={blocked || t`A code anyone can enter; uploads the profile`}
        disabled={blocked !== ''}
        onClick={() => setAsking(true)}
      />
      <ShareRow
        icon={<Save size={ICON} />}
        title={t`.r2z file`}
        hint={blocked || t`A file to send, with your config files`}
        disabled={blocked !== ''}
        onClick={() => {
          saveR2z().catch(reportError(t`Could not save the file`))
        }}
      />
      <ShareRow
        icon={<Package size={ICON} />}
        title={t`${{ source: sourceLabel('thunderstore') }} modpack`}
        hint={blocked || t`A zip to publish on ${{ source: sourceLabel('thunderstore') }}`}
        disabled={blocked !== ''}
        opens={true}
        onClick={() => setPacking(true)}
      />
      {packing ? (
        <ModpackDialog game={game} profileId={profileId} onClose={() => setPacking(false)} />
      ) : null}
      <ConfirmationDialog
        open={asking}
        title={t`Share as ${{ manager: R2MODMAN }} code?`}
        body={t`This uploads the profile to ${{ source: sourceLabel('thunderstore') }} and gives a public code.`}
        confirmLabel={t`Upload`}
        busy={publishing}
        onCancel={() => setAsking(false)}
        onConfirm={publish}
      />
    </>
  )
}

export function MorePage({ built }: { built: ShareBuild }) {
  const { t } = useLingui()
  const { info, setView, game, profileId, keys } = built
  const gameName = useGameName()
  const finding = useShareDialog((s) => s.finding)
  const thunderstore = useProfiles((s) => s.game?.sources?.includes('thunderstore') === true)
  const [previewing, setPreviewing] = useState(false)
  const noLink = info.count === 0 || info.tooLarge
  // These exports read the saved profile, so a selection of its mods cannot go through them.
  let blocked = keys.length > 0 ? t`Sends whole profiles only` : ''
  if (info.count === 0) {
    blocked = t`Local archives cannot go here`
  }
  return (
    <SharePage>
      <ShareRows label={t`More ways to share`}>
        <ShareRow
          icon={<MessageSquare size={ICON} />}
          title={t`Copy as a message`}
          hint={t`The link with a short summary`}
          disabled={noLink || finding}
          onClick={() =>
            copyText(shareMessage(info, gameName), t`Message copied`, () => setView('messaged'))
          }
        />
        <ShareRow
          icon={<List size={ICON} />}
          title={t`Mod list`}
          hint={t`Text for ${{ app: sourceLabel('discord') }} or a forum`}
          opens={true}
          onClick={() => setView('list')}
        />
        <NexusRow game={game} profileId={profileId} blocked={blocked} />
        {thunderstore ? (
          <ThunderstoreRows game={game} profileId={profileId} blocked={blocked} />
        ) : null}
        <ShareRow
          icon={<Eye size={ICON} />}
          title={t`Preview`}
          hint={t`See the page your link opens`}
          opens={true}
          disabled={noLink}
          onClick={() => setPreviewing(true)}
        />
      </ShareRows>
      <PreviewDialog info={info} open={previewing} onClose={() => setPreviewing(false)} />
    </SharePage>
  )
}

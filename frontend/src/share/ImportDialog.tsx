import { useLingui } from '@lingui/react/macro'
import { Box, LinearProgress, Typography } from '@mui/material'
import { useLoaded } from '@rethunk/react-load-hooks'
import { type ReactNode, useCallback, useEffect } from 'react'
import { ImportsModsFolder } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/service.ts'
import { MOD_ORGANIZER_2, STARDROP, VORTEX } from '../brand/productNames.ts'
import { localId } from '../mods/dependents.ts'
import { useCurrentGame } from '../nav/currentGame.ts'
import { useGameModsDialog } from '../profiles/gameModsDialog.ts'
import { useProfiles } from '../profiles/store.ts'
import { useNexus } from '../settings/nexus.ts'
import { AppDialog } from '../shell/dialog/AppDialog.tsx'
import { calloutFill, calloutLine } from '../theme/callout.ts'
import { space } from '../theme/density.ts'
import { reportUnexpected } from '../toasts/report.ts'
import { CollectionNotes } from './CollectionNotes.tsx'
import { CompareSummary } from './CompareSummary.tsx'
import { ImportFooter } from './ImportFooter.tsx'
import { ImportInput } from './ImportInput.tsx'
import { ImportMods } from './ImportPreview.tsx'
import { CarriedFiles, ImportNotes } from './ImportProblems.tsx'
import { type ImportSource, ImportSources } from './ImportSources.tsx'
import { missingModName, type ShownPreview, summarize } from './logic.ts'
import { useManagerPane } from './ManagerPane.tsx'
import { SaveImportedTemplateHost } from './SaveImportedTemplate.tsx'
import { seedPreview } from './seedPreview.ts'
import { type ImportRequest, useImportDialog } from './store.ts'
import { type Tab as TabId, useImportFlow } from './useImportFlow.ts'
import { useImportSubtitle } from './useImportSubtitle.ts'

function MissingMods({
  ids,
  mods,
}: {
  ids: string[]
  mods: { name: string; ids?: string[] | null }[]
}) {
  const { t } = useLingui()
  return (
    <Box
      sx={{
        mb: space.gap,
        px: space.pad,
        py: space.gap,
        bgcolor: calloutFill('warning'),
        border: '1px solid',
        borderColor: calloutLine('warning'),
        borderRadius: '4px',
      }}
    >
      <Typography variant="body2" color="text.secondary" sx={{ fontWeight: 600 }}>
        {t`Not found in the Mods folder`}
      </Typography>
      <Box
        component="ul"
        sx={{ m: 0, pl: space.pad, fontSize: 'base.fontSize', color: 'text.secondary' }}
      >
        {ids.map((id) => {
          const name = missingModName(id, mods)
          return (
            <li key={id} title={localId(id)}>
              {name ?? localId(id)}
            </li>
          )
        })}
      </Box>
    </Box>
  )
}

function useSeedPreview(
  request: ImportRequest,
  flow: {
    setTab: (tab: TabId) => void
    setText: (text: string) => void
    previewLink: (value: string) => Promise<void>
    previewFile: (file: string) => Promise<void>
    previewData: (data: string) => Promise<void>
    previewExternal: (value: NonNullable<ImportRequest['external']>) => Promise<void>
    previewCollectionUpdate: () => Promise<void>
  },
) {
  const {
    setTab,
    setText,
    previewLink,
    previewFile,
    previewData,
    previewExternal,
    previewCollectionUpdate,
  } = flow
  useEffect(() => {
    seedPreview(request, {
      setTab,
      setText,
      previewLink,
      previewFile,
      previewData,
      previewExternal,
      previewCollectionUpdate,
    }).catch(reportUnexpected)
  }, [
    request,
    setTab,
    setText,
    previewLink,
    previewFile,
    previewData,
    previewExternal,
    previewCollectionUpdate,
  ])
}

// Before a preview: the grid of places a profile comes from, the link or file field, or other managers' profiles.
function ImportPane({
  flow,
  game,
  close,
  manager,
  received,
}: {
  received: boolean
  flow: ReturnType<typeof useImportFlow>
  game: string
  close: () => void
  // The other-managers step's body, read by the dialog so its footer can sit in the dialog's footer.
  manager: ReactNode
}) {
  const { data: modsFolder } = useLoaded(
    () => ImportsModsFolder(game),
    [game],
    false,
    reportUnexpected,
  )
  const { setTab } = flow
  // Stable, so the memoised sources skip the redraw when the folder check finishes.
  const choose = useCallback(
    (picked: ImportSource) => {
      if (picked === 'folder') {
        close()
        useGameModsDialog.getState().open(game)
        return
      }
      setTab(picked)
    },
    [close, game, setTab],
  )
  const { t } = useLingui()
  if (received && flow.busy) {
    return (
      <Typography sx={{ px: 3, py: space.pad }}>{t`Checking the mods in this profile…`}</Typography>
    )
  }
  if (flow.tab === 'choose') {
    return <ImportSources modsFolder={modsFolder} onChoose={choose} />
  }
  if (flow.tab === 'manager') {
    return manager
  }
  return <ImportInput flow={flow} />
}

// The preview's mods, without the dependencies it would add when the player asked for the share as it is.
const chosenMods = (preview: ShownPreview, asIs: boolean) =>
  asIs ? preview.mods.filter((m) => m.state !== 'dependency') : preview.mods

// The other-managers step keeps its own footer; a preview has the import's; the other steps have none.
function dialogFooter(
  managers: ReturnType<typeof useManagerPane>,
  flow: ReturnType<typeof useImportFlow>,
  targetName: string,
  signedIn: boolean,
): ReactNode {
  if (managers.active) {
    return managers.footer
  }
  const { preview } = flow
  if (preview === null) {
    return null
  }
  return (
    <ImportFooter
      flow={flow}
      preview={preview}
      summary={summarize(chosenMods(preview, flow.asIs), flow.excluded)}
      targetName={targetName}
      signedIn={signedIn}
    />
  )
}

// A share sent from a nearby Mortar, a collection update or a handed-over profile has no earlier step to go back to.
function canGoBack(
  request: ImportRequest,
  flow: { preview: unknown; tab: TabId; external: unknown },
) {
  if (flow.preview === null) {
    return flow.tab !== 'choose' && !flow.external
  }
  return !(request.tab === 'data' || request.collectionUpdate || request.external)
}

// Everything between a preview's header and footer; it scrolls as one.
function PreviewBody({
  flow,
  preview,
  targetName,
}: {
  flow: ReturnType<typeof useImportFlow>
  preview: ShownPreview
  targetName: string
}) {
  const missing = flow.external?.missing ?? []
  return (
    <Box sx={{ flex: '1 1 auto', minHeight: 0, overflowY: 'auto', px: 3, py: space.pad }}>
      {missing.length > 0 ? <MissingMods ids={missing} mods={preview.mods} /> : null}
      {targetName && !flow.external ? (
        <CompareSummary preview={preview} targetName={targetName} />
      ) : null}
      {preview.collection ? <CollectionNotes collection={preview.collection} /> : null}
      <ImportNotes problems={preview.problems} />
      <CarriedFiles preview={preview} />
      <ImportMods
        preview={preview}
        mods={chosenMods(preview, flow.asIs)}
        excluded={flow.excluded}
        onToggle={flow.toggle}
        withCode={flow.withCode}
        onWithCode={flow.setWithCode}
      />
    </Box>
  )
}

function Body({ request }: { request: ImportRequest }) {
  const { t } = useLingui()
  const close = useImportDialog((s) => s.close)
  const game = useCurrentGame()
  const targetName = useProfiles((s) => s.profiles.find((p) => p.id === request.profileId)?.name)
  const signedIn = useNexus((s) => s.signedIn)
  const flow = useImportFlow(game, request.profileId, close, request.external)
  const { setTab } = flow
  const source = flow.external?.source ?? ''
  const manager = SOURCE_NAMES[source] ?? source
  useSeedPreview(request, flow)
  const managers = useManagerPane({
    game,
    active: flow.tab === 'manager' && flow.preview === null,
    onFolder: (folder) => flow.previewLocalProfile(folder).catch(reportUnexpected),
    onExternal: (found) => flow.previewExternal(found).catch(reportUnexpected),
    onDone: close,
  })

  const { preview } = flow
  // Closing mid-import would fail the profile in flight, which has no preview left.
  const working = flow.busy || managers.busy
  const summary = preview ? summarize(chosenMods(preview, flow.asIs), flow.excluded) : null
  const subtitle = useImportSubtitle()
  const named = preview?.name.trim() ?? ''
  const steps: Record<TabId, string> = {
    choose: '',
    link: t`Link or code`,
    file: t`File`,
    manager: t`Another mod manager`,
  }
  const heading = manager ? t`Import from ${manager}` : t`Import a profile`
  // A share that arrived with its contents has nothing to choose, so no step is named.
  const received = request.tab === 'data'
  const step = flow.external || received ? '' : steps[flow.tab]
  const back = () => {
    const previewing = preview !== null
    const typed = flow.text
    flow.reset()
    if (previewing) {
      // Back from a preview returns to what was pasted, so it can be corrected.
      flow.setText(typed)
    } else {
      setTab('choose')
    }
  }
  const canBack = canGoBack(request, flow)
  const footer = dialogFooter(managers, flow, targetName ?? '', signedIn)
  return (
    <AppDialog
      closeButton={true}
      open={true}
      onClose={working ? () => undefined : flow.dismiss}
      onBack={canBack && !working ? back : undefined}
      title={named ? t`Import ${{ name: named }}` : heading}
      subtitle={
        preview && summary
          ? [named ? manager : '', subtitle(preview, summary)].filter(Boolean).join(' · ')
          : step
      }
      // A link or file to choose needs a narrow dialog; the preview's tiles need the room.
      size={preview ? 'xl' : 'lg'}
      flush={true}
      footer={footer}
    >
      {/* Reading a link, code or file, or importing, can take a while: a thin bar says it is under way. */}
      <Box sx={{ height: 2, flexShrink: 0 }}>
        {flow.busy ? <LinearProgress sx={{ height: 2 }} aria-label={t`Working`} /> : null}
      </Box>
      {preview ? (
        <PreviewBody flow={flow} preview={preview} targetName={targetName ?? ''} />
      ) : (
        <ImportPane
          flow={flow}
          game={game}
          close={close}
          manager={managers.body}
          received={received}
        />
      )}
    </AppDialog>
  )
}

// SOURCE_NAMES are the product names of the mod managers Mortar imports profiles from, keyed by migrate's source kind.
const SOURCE_NAMES: Record<string, string> = {
  mo2: MOD_ORGANIZER_2,
  stardrop: STARDROP,
  vortex: VORTEX,
}

export function ImportDialog() {
  const request = useImportDialog((s) => s.request)
  return (
    <>
      <SaveImportedTemplateHost />
      {request ? <Body key={request.run} request={request} /> : null}
    </>
  )
}

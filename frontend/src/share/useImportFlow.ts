import { msg, plural } from '@lingui/core/macro'
import { useCallback, useRef, useState } from 'react'
import type { ProfilePreview } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/migrate/models.ts'
import { RegisterLinks } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/nxmsvc/service.ts'
import { SetLastGame } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/settings/service.ts'
import type {
  Preview,
  Result,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/sharesvc/models.ts'
import {
  Discard,
  Import,
  PickFile,
  PreviewCollectionUpdate,
  PreviewData,
  PreviewExternal,
  PreviewFile,
  PreviewLink,
  PreviewLocalProfile,
  ReadClipboard,
  Replace,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/sharesvc/service.ts'
import { i18n } from '../i18n/index.ts'
import { startHandoff } from '../install/handoff.ts'
import { rememberLanProfile } from '../lan/resume.ts'
import { useNav } from '../nav/store.ts'
import { useProfiles } from '../profiles/store.ts'
import { useQueue } from '../queue/store.ts'
import { reportUnexpected, toastError } from '../toasts/report.ts'
import { useToasts } from '../toasts/store.ts'
import { beginWork } from '../toasts/usePending.ts'
import { trackImport } from './importCompletion.ts'
import { importErrorMessage, runErrorMessage } from './importError.ts'
import { leftOutAtFirst, type ShownPreview, shownPreview } from './logic.ts'
import { promptSaveImported } from './savePrompt.ts'
import {
  type ImportOptions,
  type ImportRequest,
  importAfterSignIn,
  useImportDialog,
} from './store.ts'

function shouldOpenQueueAfterImport(queued: number): boolean {
  return queued > 0
}

// What reopens the same preview after the Nexus sign-in detour.
function signInOptions(options: {
  profileId: string
  external: ProfilePreview | undefined
  folder: string
  tab: Tab
  path: string
  text: string
  request: ImportRequest | null
}): ImportOptions {
  const { profileId, external, folder, tab, path, text, request } = options
  const lan = {
    ...(request?.lan ? { lan: request.lan } : {}),
    ...(request?.onImported ? { onImported: request.onImported } : {}),
  }
  if (external) {
    return { profileId, external, ...lan }
  }
  if (folder) {
    return { profileId, managers: true }
  }
  if (request?.collectionUpdate) {
    return { profileId, collectionUpdate: true, ...lan }
  }
  if (request?.tab === 'data') {
    return { profileId, data: request.seed, ...lan }
  }
  return tab === 'file' ? { profileId, file: path, ...lan } : { profileId, link: text, ...lan }
}

function toggleExcluded(previous: ReadonlySet<string>, key: string): ReadonlySet<string> {
  const next = new Set(previous)
  if (!next.delete(key)) {
    next.add(key)
  }
  return next
}

type PreviewState = {
  latest: { current: number }
  setPreviewBusy: (busy: boolean) => void
  setError: (error: string) => void
  setPreview: (preview: ShownPreview | null) => void
  setExcluded: (excluded: ReadonlySet<string>) => void
}

async function showPreview(pending: Promise<Preview>, state: PreviewState) {
  const { latest, setPreviewBusy, setError, setPreview, setExcluded } = state
  const n = latest.current + 1
  latest.current = n
  setPreviewBusy(true)
  setError('')
  try {
    const shown = shownPreview(await pending)
    if (n === latest.current) {
      setPreview(shown)
      setExcluded(leftOutAtFirst(shown))
    }
  } catch (e) {
    if (n === latest.current) {
      setPreview(null)
      setError(importErrorMessage(e))
    }
  } finally {
    if (n === latest.current) {
      setPreviewBusy(false)
    }
  }
}

// Shows what an import filled: the open profile refreshed, or the new one opened on its game's page.
// A new profile registers mortar:// and .mortar (idempotent): an import can arrive before first run finished,
// including via the Nexus sign-in detour, which leaves the setup route behind.
export async function showImported(game: string, intoOpen: boolean, id: string) {
  if (intoOpen) {
    await useProfiles.getState().refresh()
  } else {
    await useProfiles.getState().load(game)
    useProfiles.getState().open(id)
    useNav.getState().openGame(game)
    await SetLastGame(game)
    RegisterLinks().catch(reportUnexpected)
  }
}

function announceCollection(applied: Result['collection']) {
  if (!applied) {
    return
  }
  useToasts.getState().push({
    kind: applied.error ? 'warning' : 'success',
    title: i18n._(
      msg`${plural(
        { count: applied.fomodMods },
        {
          one: `Applied the curator's choices for # mod and ${plural({ configs: applied.configs }, { one: '# config file', other: '# config files' })}`,
          other: `Applied the curator's choices for # mods and ${plural({ configs: applied.configs }, { one: '# config file', other: '# config files' })}`,
        },
      )}`,
    ),
    ...(applied.error ? { body: applied.error } : {}),
  })
}

// Names what an import could not add, and why.
function announceSkipped(missed: Result['skipped']) {
  if (!missed?.length) {
    return
  }
  const parts: Record<string, string> = {
    configs: i18n._(msg`Config files`),
    notes: i18n._(msg`Mod notes`),
    groups: i18n._(msg`Groups`),
    choices: i18n._(msg`Problem choices`),
    order: i18n._(msg`Mod order`),
  }
  useToasts.getState().push({
    kind: 'warning',
    title: i18n._(msg`Some of the import could not be added`),
    body: missed?.map((s) => `${s.name || parts[s.part ?? ''] || s.part}: ${s.reason}`).join('\n'),
  })
}

// Tells what an import did: the downloads it queued, and the name a new profile took when the shared one was taken.
function announce(
  result: Result,
  intoOpen: boolean,
  notice: { game: string; name: string | undefined; settings: number },
) {
  const { game, name: sharedName, settings: pendingSettings } = notice
  const { name } = result.profile
  const { queued } = result
  trackImport(
    result,
    (batchId) => useQueue.getState().openHistory(batchId),
    pendingSettings,
    useQueue.getState().state.items,
  )
  const renamed = !intoOpen && sharedName !== undefined && name !== sharedName
  const body = [
    queued > 0
      ? plural({ count: queued }, { one: '# download queued', other: '# downloads queued' })
      : i18n._(msg`Nothing to download`),
    renamed ? i18n._(msg`A profile with that name already exists, so this one is "${name}"`) : '',
  ]
    .filter(Boolean)
    .join('. ')
  useToasts.getState().push({
    kind: 'info',
    title: queued > 0 ? i18n._(msg`Importing into ${name}`) : i18n._(msg`Imported ${name}`),
    body,
    changes: [result.profile.lastChange ?? ''],
    ...(intoOpen
      ? {}
      : {
          action: {
            label: i18n._(msg`Save as template`),
            run: () =>
              promptSaveImported({ game, profileId: result.profile.id, name: sharedName ?? name }),
          },
        }),
  })
  announceCollection(result.collection)
  if (shouldOpenQueueAfterImport(queued)) {
    useQueue.getState().setOpen(true)
  }
}

async function afterImport(
  game: string,
  intoOpen: boolean,
  result: Result,
  notice: { name: string | undefined; settings: number },
) {
  try {
    await showImported(game, intoOpen, result.profile.id)
    announce(result, intoOpen, { game, ...notice })
    announceSkipped(result.skipped)
  } catch (e) {
    toastError(i18n._(msg`Imported, but could not show the profile`), e)
  }
}

// Each place an import can come from, previewed for game; a picked file is also remembered as the path shown.
function usePreviewSources(
  game: string,
  profileId: string,
  show: (pending: Promise<Preview>) => Promise<void>,
  setPath: (path: string) => void,
) {
  const previewLink = useCallback(
    async (value: string) => {
      if (await startHandoff(value)) {
        return
      }
      await show(PreviewLink(game, value, profileId))
    },
    [game, profileId, show],
  )
  const previewFile = useCallback(
    (file: string) => {
      setPath(file)
      return show(PreviewFile(game, file, profileId))
    },
    [game, profileId, show, setPath],
  )
  const previewData = useCallback(
    (data: string) => show(PreviewData(game, data, profileId)),
    [game, profileId, show],
  )
  const previewCollectionUpdate = useCallback(
    () => show(PreviewCollectionUpdate(game, profileId)),
    [game, profileId, show],
  )
  const previewLocalProfile = useCallback(
    (folder: string) => show(PreviewLocalProfile(game, folder, profileId)),
    [game, profileId, show],
  )
  const previewExternal = useCallback(
    (value: ProfilePreview) => show(PreviewExternal(game, value, profileId)),
    [game, profileId, show],
  )
  return {
    previewLink,
    previewFile,
    previewData,
    previewCollectionUpdate,
    previewExternal,
    previewLocalProfile,
  }
}

export type Tab = 'choose' | 'link' | 'file' | 'manager'

// The rows an import leaves out: the unticked ones, and as-is every dependency the share did not list (Thunderstore's
// are left out by the queue).
function skipped(
  preview: ShownPreview | null,
  excluded: ReadonlySet<string>,
  asIs: boolean,
): string[] {
  const deps = asIs
    ? (preview?.mods ?? []).filter((m) => m.state === 'dependency').map((m) => m.key)
    : []
  return [...excluded, ...deps]
}

// The plugin DLLs a code carries stay out until the player opts in; the backend enforces the same default.
function useCodeOptIn(preview: ShownPreview | null, excluded: ReadonlySet<string>) {
  // The opt-in belongs to the preview it was ticked on, so a new preview starts unticked.
  const [opt, setOpt] = useState<{ on: boolean; for: ShownPreview | null }>({
    on: false,
    for: null,
  })
  const withCode = opt.on && opt.for === preview
  const setWithCode = (on: boolean) => setOpt({ on, for: preview })
  const code = (preview?.mods ?? []).filter((m) => m.filesFrom === 'code').map((m) => m.key)
  const leftOut = withCode ? excluded : new Set([...excluded, ...code])
  return { withCode, setWithCode, leftOut }
}

// The preview actions the dialog's controls call; the external and local ones also remember what was previewed, for
// the sign-in detour and Back.
function useRememberedPreviews(
  sources: ReturnType<typeof usePreviewSources>,
  setters: {
    setText: (text: string) => void
    setExternal: (value: ProfilePreview | undefined) => void
    setFolder: (folder: string) => void
  },
) {
  const { setText, setExternal, setFolder } = setters
  const { previewLink, previewFile } = sources
  const { previewExternal: showExternal, previewLocalProfile: showLocal } = sources
  const previewExternal = useCallback(
    (value: ProfilePreview) => {
      setExternal(value)
      return showExternal(value)
    },
    [showExternal, setExternal],
  )
  const previewLocalProfile = useCallback(
    (picked: string) => {
      setFolder(picked)
      return showLocal(picked)
    },
    [showLocal, setFolder],
  )
  const paste = async () => {
    const clip = await ReadClipboard()
    setText(clip)
    await previewLink(clip)
  }
  const pick = async () => {
    const file = await PickFile()
    if (file) {
      await previewFile(file)
    }
  }
  return { previewExternal, previewLocalProfile, paste, pick }
}

// The import dialog's state: what was typed or picked, the preview it produced and the mods unticked.
export function useImportFlow(
  game: string,
  profileId: string,
  close: () => void,
  seedExternal: ProfilePreview | undefined,
) {
  const [tab, setTab] = useState<Tab>('choose')
  const [text, setText] = useState('')
  const [path, setPath] = useState('')
  const [external, setExternal] = useState(seedExternal)
  const [folder, setFolder] = useState('')
  const [preview, setPreview] = useState<ShownPreview | null>(null)
  const [excluded, setExcluded] = useState<ReadonlySet<string>>(new Set())
  const { withCode, setWithCode, leftOut } = useCodeOptIn(preview, excluded)
  const [asIs, setAsIs] = useState(false)
  const [error, setError] = useState('')
  const [previewBusy, setPreviewBusy] = useState(false)
  const [importBusy, setImportBusy] = useState(false)
  const latest = useRef(0)
  const importing = useRef(false)
  const show = useCallback(
    (pending: Promise<Preview>) =>
      showPreview(pending, { latest, setPreviewBusy, setError, setPreview, setExcluded }),
    [],
  )
  const sources = usePreviewSources(game, profileId, show, setPath)
  const { previewExternal, previewLocalProfile, paste, pick } = useRememberedPreviews(sources, {
    setText,
    setExternal,
    setFolder,
  })
  const reset = () => {
    latest.current += 1
    setPreviewBusy(false)
    Discard().catch(reportUnexpected)
    setPreview(null)
    setExcluded(new Set())
    setAsIs(false)
    setError('')
    setText('')
    setPath('')
    setExternal(undefined)
    setFolder('')
  }
  const toggle = (key: string) => setExcluded((prev) => toggleExcluded(prev, key))
  const run = async (intoOpen: boolean, replace = false) => {
    if (!beginWork(importing)) {
      return
    }
    setImportBusy(true)
    const request = useImportDialog.getState().request
    try {
      const session = preview?.session ?? ''
      const skip = skipped(preview, leftOut, asIs)
      const result = replace
        ? await Replace(game, session, profileId, skip, asIs, withCode)
        : await Import(game, session, intoOpen ? profileId : '', skip, asIs, withCode)
      if (request?.lan) {
        rememberLanProfile(request.lan, result.profile.id)
      }
      request?.onImported?.(result)
      await afterImport(game, replace || intoOpen, result, {
        name: preview?.name,
        settings: preview?.settings ?? 0,
      })
      if (useImportDialog.getState().request?.run === request?.run) {
        close()
      }
    } catch (e) {
      setError(runErrorMessage(e))
    } finally {
      importing.current = false
      setImportBusy(false)
    }
  }
  const signIn = () => {
    close()
    importAfterSignIn(
      signInOptions({
        profileId,
        external,
        folder,
        tab,
        path,
        text,
        request: useImportDialog.getState().request,
      }),
    )
  }

  return {
    external,
    tab,
    setTab,
    text,
    setText,
    path,
    preview,
    excluded: leftOut,
    asIs,
    setAsIs,
    withCode,
    setWithCode,
    error,
    busy: previewBusy || importBusy,
    ...sources,
    previewExternal,
    previewLocalProfile,
    paste,
    pick,
    reset,
    dismiss: close,
    toggle,
    run,
    runReplace: () => run(true, true),
    signIn,
  }
}

export type ImportFlow = ReturnType<typeof useImportFlow>
export { shouldOpenQueueAfterImport }

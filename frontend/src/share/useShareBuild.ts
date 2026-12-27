import { useLingui } from '@lingui/react/macro'
import { sameValue } from '@rethunk/react-load-hooks'
import { useEffect, useRef, useState } from 'react'
import { FindSources } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/nexussvc/service.ts'
import type { Saved } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/sharesvc/models.ts'
import {
  SaveFile,
  Share,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/sharesvc/service.ts'
import { useCurrentGame } from '../nav/currentGame.ts'
import { profileById, useProfiles } from '../profiles/store.ts'
import { useSettings } from '../settings/store.ts'
import { reportUnexpected, toastError } from '../toasts/report.ts'
import { useToasts } from '../toasts/store.ts'
import { usePending } from '../toasts/usePending.ts'
import { type ShownInfo, shownInfo } from './logic.ts'
import { shareIncludeDefaults, toShareInclude } from './shareDefaults.ts'
import { useShareDialog } from './store.ts'

// Looks up the pages and files missing from the profile once per opening, so Left out lists only what has no match.
function useFindLeftOut(info: ShownInfo | null, game: string, profileId: string) {
  const searched = useRef('')
  useEffect(() => {
    if (!profileId) {
      searched.current = ''
      return
    }
    if (searched.current === profileId || !info?.leftOut.some((o) => o.key)) {
      return
    }
    searched.current = profileId
    useShareDialog.setState({ finding: true })
    FindSources(game, profileId)
      .then(({ profile, found }) => {
        if (found > 0) {
          useProfiles.getState().replace(profile)
        }
      })
      .catch(reportUnexpected)
      .finally(() => useShareDialog.setState({ finding: false }))
  }, [info, game, profileId])
}

export type ShareView =
  | 'send'
  | 'nearby'
  | 'sent'
  | 'saved'
  | 'linked'
  | 'messaged'
  | 'more'
  | 'list'
  | 'choose'
  | 'mods'
  | 'left-out'

export function useShareBuild() {
  const { t } = useLingui()
  const profileId = useShareDialog((s) => s.profileId)
  const keys = useShareDialog((s) => s.keys)
  const close = useShareDialog((s) => s.close)
  const game = useCurrentGame()
  const [view, setView] = useState<ShareView>('send')
  const [info, setInfo] = useState<ShownInfo | null>(null)
  const [include, setInclude] = useState(() => shareIncludeDefaults(useSettings.getState()))
  // A source found or named while the dialog is open changes what the share can carry.
  const entries = useProfiles((s) => profileById(profileId)(s)?.entries)
  const [saved, setSaved] = useState<Saved | null>(null)
  useEffect(() => {
    if (!profileId) {
      return
    }
    // An equal set keeps its object, so opening the dialog builds the share once, not again for the reset.
    const defaults = shareIncludeDefaults(useSettings.getState())
    setInclude((cur) => (sameValue(cur, defaults) ? cur : defaults))
    setView('send')
    setInfo(null)
    setSaved(null)
  }, [profileId])
  useEffect(() => {
    if (!profileId || entries === undefined) {
      return
    }
    let stale = false
    Share(game, profileId, keys, toShareInclude(include)).then(
      (next) => {
        if (!stale) {
          setInfo(shownInfo(next))
        }
      },
      (e: unknown) => {
        if (stale) {
          return
        }
        toastError(t`Could not build the link`, e)
        close()
      },
    )
    return () => {
      stale = true
    }
  }, [profileId, keys, game, close, include, t, entries])
  useFindLeftOut(info, game, profileId)
  const [saving, runSave] = usePending()
  const saveFile = () =>
    runSave(
      async () => {
        const result = await SaveFile(game, profileId, keys, toShareInclude(include))
        if (result.path) {
          setSaved(result)
          setView('saved')
          useToasts.getState().push({ kind: 'success', title: t`File saved` })
        }
      },
      { errorTitle: t`Could not save the file` },
    )
  return {
    view,
    setView,
    saved,
    saving,
    saveFile,
    profileId,
    keys,
    close,
    game,
    info,
    include,
    setInclude,
  }
}

/** What every page of the dialog reads, once the share is built. */
export type ShareBuild = ReturnType<typeof useShareBuild> & { info: ShownInfo }

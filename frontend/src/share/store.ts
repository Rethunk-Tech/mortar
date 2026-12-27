import { create } from 'zustand'
import type { ProfilePreview } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/migrate/models.ts'
import { Discard } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/sharesvc/service.ts'
import type { LanOrigin } from '../lan/resume.ts'
import { openSettings, useNav } from '../nav/store.ts'
import { useNexus } from '../settings/nexus.ts'
import { reportUnexpected } from '../toasts/report.ts'
import type { Destination } from './methods.ts'
import type { ModListFormat } from './modList.ts'

let runs = 0

// What Import was showing when it sent the user to sign in to Nexus Mods.
let waiting: ImportOptions | null = null

useNexus.subscribe((state, prev) => {
  if (state.signedIn && !prev.signedIn && waiting) {
    const options = waiting
    waiting = null
    useImportDialog.getState().open(options)
  }
})

// Leaving Settings without signing in drops the wait, so a later sign-in elsewhere does not reopen Import.
useNav.subscribe((state) => {
  if (state.route.name !== 'settings') {
    waiting = null
  }
})

export const useShareDialog = create<{
  profileId: string
  keys: string[]
  // Where the dialog opens, instead of on the destination grid.
  destination: Destination | null
  listFormat: ModListFormat
  // Mortar is looking up the pages of the mods the share leaves out.
  finding: boolean
  open: (profileId: string, keys?: string[], destination?: Destination) => void
  close: () => void
  setListFormat: (listFormat: ModListFormat) => void
}>((set) => ({
  profileId: '',
  keys: [],
  destination: null,
  listFormat: 'markdown',
  finding: false,
  open: (profileId, keys, destination) =>
    set({ profileId, keys: keys ?? [], destination: destination ?? null }),
  close: () => set({ profileId: '', keys: [], destination: null }),
  setListFormat: (listFormat) => set({ listFormat }),
}))

export const openShare = (profileId: string, keys: string[] = [], destination?: Destination) =>
  useShareDialog.getState().open(profileId, keys, destination)

export type ImportOptions = {
  // The profile "Add to" would fill, when the import was opened from one.
  profileId?: string
  // A link or a .mortar file's path to preview at once.
  link?: string
  file?: string
  data?: string
  external?: ProfilePreview
  collectionUpdate?: boolean
  // The sending computer's profile, when a paired share carried one: where the import lands is remembered.
  lan?: LanOrigin
  // Opens straight on the list of other mod managers' profiles.
  managers?: boolean
}

export type ImportRequest = {
  profileId: string
  // `choose` opens on the grid of places a profile can come from, when nothing was handed to the dialog.
  tab: 'choose' | 'link' | 'file' | 'data' | 'manager'
  seed: string
  // Changes on every open, so opening again with the same seed previews again.
  run: number
  external?: ProfilePreview
  collectionUpdate?: boolean
  lan?: LanOrigin
}

export const useImportDialog = create<{
  request: ImportRequest | null
  open: (options: ImportOptions) => void
  close: () => void
}>((set) => ({
  request: null,
  open: ({
    profileId = '',
    link = '',
    file = '',
    data = '',
    external,
    collectionUpdate,
    lan,
    managers,
  }) => {
    runs += 1
    let tab: ImportRequest['tab'] = link || external || collectionUpdate ? 'link' : 'choose'
    if (file) {
      tab = 'file'
    }
    if (data) {
      tab = 'data'
    }
    if (managers) {
      tab = 'manager'
    }
    set({
      request: {
        profileId,
        tab,
        seed: data || file || link,
        run: runs,
        ...(external ? { external } : {}),
        ...(collectionUpdate ? { collectionUpdate: true } : {}),
        ...(lan ? { lan } : {}),
      },
    })
  },
  close: () => {
    set({ request: null })
    Discard().catch(reportUnexpected)
  },
}))

export const openImport = (options: ImportOptions = {}) => useImportDialog.getState().open(options)

// Opens Settings on Nexus Mods; once the account signs in, Import opens again on the same link or file and previews it afresh.
export function importAfterSignIn(options: ImportOptions) {
  waiting = options
  openSettings('accounts')
}

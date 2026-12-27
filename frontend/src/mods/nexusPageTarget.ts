import { create } from 'zustand'

type Target = {
  game: string
  profileId: string
  modKey: string
  name: string
}

/** The mod whose Nexus page is being named; the mod menu and the Share dialog both ask. */
export const useNexusPageTarget = create<{
  target: Target | null
  show: (t: Target | null) => void
}>((set) => ({
  target: null,
  show: (target) => set({ target }),
}))

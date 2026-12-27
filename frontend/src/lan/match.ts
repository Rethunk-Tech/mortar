import { create } from 'zustand'
import type { Match } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/lan/models.ts'
import { AskPair } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/lan/service.ts'

/** The request to pair on screen, whichever computer asked. */
export const useMatch = create<{ match: Match | null }>(() => ({ match: null }))

/** Requests this person called off while waiting on the other computer. */
export const cancelled = new Set<string>()

export const closeMatch = (id: string) =>
  useMatch.setState((state) => (state.match?.id === id ? { match: null } : state))

/** Asks the computer at address to pair, and shows the number to compare. */
export const askPair = async (address: string): Promise<void> => {
  const match = await AskPair(address)
  useMatch.setState({ match })
}

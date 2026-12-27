import { useLingui } from '@lingui/react/macro'
import { useCallback, useEffect, useRef, useState } from 'react'
import type { Peer } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/lan/models.ts'
import { Peers } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/lan/service.ts'
import { toastError } from '../toasts/report.ts'

// Under the service's 6 s peer lifetime, so a computer that leaves drops off within one look, and well inside its 30 s
// browse interest, which each look renews.
const refreshInterval = 5000

// The computers sharing nearby: one look now, then another on a timer.
export function usePeerLook() {
  const { t } = useLingui()
  const [peers, setPeers] = useState<Peer[]>([])
  const [looked, setLooked] = useState(false)
  const lookedOnce = useRef<boolean>(false)
  const lastPeers = useRef('[]')
  const look = useCallback(() => {
    Peers()
      .then((next) => {
        // An unchanged answer sets nothing: even an updater that keeps the old list commits a render.
        const seen = JSON.stringify(next ?? [])
        if (seen !== lastPeers.current) {
          lastPeers.current = seen
          setPeers(next ?? [])
        }
      })
      .catch((error: unknown) => {
        toastError(t`Could not find Mortar users`, error)
      })
      .finally(() => {
        // Set once: a repeated set still commits a render that changes nothing.
        if (!lookedOnce.current) {
          lookedOnce.current = true
          setLooked(true)
        }
      })
  }, [t])
  useEffect(() => {
    look()
    const timer = globalThis.setInterval(look, refreshInterval)
    return () => globalThis.clearInterval(timer)
  }, [look])
  return { peers, looked, look }
}

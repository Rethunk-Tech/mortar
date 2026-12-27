import { useLingui } from '@lingui/react/macro'
import { useEffect, useState } from 'react'

export type LaunchPage = 'folder' | 'versions' | 'saves' | 'options' | 'presets' | 'server'

/** The page open inside Edit profile's Launch tab, and the row it was opened from. */
export function useLaunchPage(dialogOpen: boolean, rejected: boolean) {
  const { t } = useLingui()
  const [page, setPage] = useState<LaunchPage | null>(null)
  const [last, setLast] = useState<LaunchPage | null>(null)
  useEffect(() => {
    if (dialogOpen) {
      setPage(null)
      setLast(null)
    }
  }, [dialogOpen])
  // Save turned down one of these fields, so its message must be on screen.
  useEffect(() => {
    if (rejected) {
      setPage('options')
    }
  }, [rejected])
  const titles: Record<LaunchPage, string> = {
    folder: t`Game folder`,
    versions: t`Newest mod versions`,
    saves: t`Saves`,
    options: t`Launch options`,
    presets: t`Launch presets`,
    server: t`Server`,
  }
  return {
    page,
    last,
    titles,
    show: (next: LaunchPage) => {
      setPage(next)
      setLast(next)
    },
    leave: () => setPage(null),
  }
}

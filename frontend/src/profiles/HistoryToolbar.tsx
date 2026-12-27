import { useLingui } from '@lingui/react/macro'
import { Button } from '@mui/material'
import { usePopoverAnchor } from '@rethunk/react-load-hooks'
import { GitCompare, RotateCcw, ShieldCheck } from 'lucide-react'
import { DialogFooter } from '../shell/dialog/AppDialog.tsx'
import { MenuAction } from '../shell/MenuAction.tsx'
import { MenuButton } from '../shell/MenuButton.tsx'

/** History's footer: what the reader can do with the timeline, and Close. */
export function HistoryToolbar({
  busy,
  canRestore,
  comparing,
  picked,
  onMark,
  onRestore,
  onToggleCompare,
  onCompare,
  onClose,
}: {
  busy: boolean
  // False until a point in the history is marked known good.
  canRestore: boolean
  comparing: boolean
  picked: number
  onMark: () => void
  onRestore: () => void
  onToggleCompare: () => void
  onCompare: () => void
  onClose: () => void
}) {
  const { t } = useLingui()
  const menu = usePopoverAnchor()
  const pick = (run: () => void) => () => {
    menu.hide()
    run()
  }
  const knownGood = (
    <MenuButton menu={menu} label={t`Known good`} disabled={busy}>
      <MenuAction
        icon={<ShieldCheck />}
        label={t`Mark current as known good`}
        onClick={pick(onMark)}
      />
      <MenuAction
        icon={<RotateCcw />}
        label={t`Restore known good`}
        disabled={!canRestore}
        reason={t`Mark a known good point first.`}
        onClick={pick(onRestore)}
      />
    </MenuButton>
  )
  return (
    <DialogFooter aside={comparing ? t`Pick two entries (${picked} of 2)` : knownGood}>
      <Button onClick={onClose}>{t`Close`}</Button>
      <Button
        variant="outlined"
        startIcon={<GitCompare size={16} />}
        aria-pressed={comparing}
        disabled={busy}
        onClick={onToggleCompare}
      >
        {comparing ? t`Stop comparing` : t`Compare two…`}
      </Button>
      {comparing ? (
        <Button variant="contained" disabled={picked !== 2} onClick={onCompare}>
          {t`Compare`}
        </Button>
      ) : null}
    </DialogFooter>
  )
}

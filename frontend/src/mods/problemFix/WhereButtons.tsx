import { useLingui } from '@lingui/react/macro'
import { ExternalLink, Plus } from 'lucide-react'
import type { Ref } from '../../../bindings/github.com/Rethunk-Tech/mortar/internal/problems/models.ts'
import { useProfiles } from '../../profiles/store.ts'
import { download } from '../../queue/actions.ts'
import { refWant } from '../../queue/refWant.ts'
import { useQueue } from '../../queue/store.ts'
import { pendingFor } from '../../queue/totals.ts'
import { reportUnexpected } from '../../toasts/report.ts'
import { openPage } from '../menu.ts'
import { FixAction } from './fixActions.tsx'

export function WhereButtons({ where, addLabel }: { where: Ref; addLabel: string }) {
  const { t } = useLingui()
  const profileId = useProfiles((s) => s.openId)
  const { url } = where
  const want = refWant(where, 'dependency')
  const queued = useQueue((s) =>
    want ? pendingFor(s.state.items, profileId, want.modId ?? 0, want.repo) : false,
  )
  if (!url) {
    return null
  }
  const open = (
    <FixAction
      icon={<ExternalLink size={16} aria-hidden={true} />}
      label={t`Open page`}
      weight="other"
      onClick={() => openPage(url)}
    />
  )
  if (!want) {
    return open
  }
  return (
    <>
      {open}
      <FixAction
        icon={<Plus size={16} aria-hidden={true} />}
        label={queued ? t`Queued` : addLabel}
        weight="main"
        disabled={queued}
        onClick={() => download([want]).catch(reportUnexpected)}
      />
    </>
  )
}

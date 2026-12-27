import { useLingui } from '@lingui/react/macro'
import { useState } from 'react'
import { profileById, useProfiles } from '../profiles/store.ts'
import { AppDialog } from '../shell/dialog/AppDialog.tsx'
import { ChoosePage, LeftOutPage, ModsPage } from './ChoosePages.tsx'
import { ListFormat } from './ListFormat.tsx'
import { MorePage } from './MorePage.tsx'
import { type LeftOutId, leftOutGroups } from './methods.ts'
import { NearbyPage } from './NearbyPage.tsx'
import { CopiedPage, SavedPage, SendPage, SentPage } from './SendPages.tsx'
import { SharePage } from './ShareRow.tsx'
import { useLeftOutTitle } from './useLeftOutTitle.ts'
import { type ShareBuild, type ShareView, useShareBuild } from './useShareBuild.ts'

const BACK: Record<ShareView, ShareView | null> = {
  send: null,
  nearby: 'send',
  sent: 'send',
  saved: 'send',
  linked: 'send',
  more: 'send',
  messaged: 'more',
  list: 'more',
  choose: 'send',
  mods: 'choose',
  'left-out': 'choose',
}

// Only the mod list's text and the two panes need the room.
const WIDE: readonly ShareView[] = ['list', 'choose']

function useGroups(built: ReturnType<typeof useShareBuild>) {
  const entries = useProfiles((s) => profileById(built.profileId)(s)?.entries)
  const onNexus = useProfiles((s) => s.game?.sources?.includes('nexus') === true)
  return leftOutGroups(built.info?.leftOut ?? [], (key) => {
    const kind = entries?.find((e) => e.key === key)?.source.kind
    return onNexus && (kind === 'local' || kind === 'nexus')
  })
}

function Page({
  built,
  groups,
  group,
  sentTo,
  onGroup,
  onSent,
}: {
  built: ShareBuild
  groups: ReturnType<typeof leftOutGroups>
  group: ReturnType<typeof leftOutGroups>[number] | undefined
  sentTo: { name: string; paired: boolean }
  onGroup: (id: LeftOutId) => void
  onSent: (to: { name: string; paired: boolean }) => void
}) {
  switch (built.view) {
    case 'send':
      return <SendPage built={built} />
    case 'nearby':
      return <NearbyPage built={built} onSent={onSent} />
    case 'sent':
      return <SentPage to={sentTo} />
    case 'saved':
      return <SavedPage built={built} />
    case 'linked':
    case 'messaged':
      return <CopiedPage built={built} />
    case 'more':
      return <MorePage built={built} />
    case 'list':
      return (
        <SharePage>
          <ListFormat />
        </SharePage>
      )
    case 'mods':
      return <ModsPage info={built.info} />
    default:
      // A group empties when its last mod gets its page.
      return built.view === 'left-out' && group ? (
        <LeftOutPage built={built} group={group} />
      ) : (
        <ChoosePage built={built} groups={groups} onGroup={onGroup} />
      )
  }
}

export function ShareDialog() {
  const { t } = useLingui()
  const built = useShareBuild()
  const { profileId, close, setView, info } = built
  const groups = useGroups(built)
  const [groupId, setGroupId] = useState<LeftOutId>('page')
  const [sentTo, setSentTo] = useState({ name: '', paired: false })
  const group = groups.find((g) => g.id === groupId)
  const view = built.view === 'left-out' && !group ? 'choose' : built.view
  const leftOutTitle = useLeftOutTitle()
  const share = info ? t`Share ${{ name: info.name }}` : ''
  const titles: Partial<Record<ShareView, string>> = {
    nearby: t`Send to a computer`,
    more: t`More ways to share`,
    list: t`Mod list`,
    choose: t`What to include`,
    mods: t`Included mods`,
    'left-out': group ? leftOutTitle(group).title : '',
  }
  const back = BACK[view]
  return (
    <AppDialog
      open={profileId !== '' && info !== null}
      onClose={close}
      onBack={back ? () => setView(back) : undefined}
      size={WIDE.includes(view) ? 'lg' : 'md'}
      height={view === 'list' ? 'min(600px, calc(100% - 64px))' : undefined}
      flush={true}
      title={titles[view] ?? share}
    >
      {info ? (
        <Page
          built={{ ...built, info }}
          groups={groups}
          group={group}
          sentTo={sentTo}
          onGroup={(id) => {
            setGroupId(id)
            setView('left-out')
          }}
          onSent={(to) => {
            setSentTo(to)
            setView('sent')
          }}
        />
      ) : null}
    </AppDialog>
  )
}

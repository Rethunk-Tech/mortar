import { msg, plural } from '@lingui/core/macro'
import { Events } from '@wailsio/runtime'
import { Take } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/tidy/service.ts'
import { i18n } from '../i18n/index.ts'
import { listNames } from '../i18n/list.ts'
import { lowerFirst } from '../i18n/lowerFirst.ts'
import { reportUnexpected } from '../toasts/report.ts'
import { useToasts } from '../toasts/store.ts'

const what = (code: string, fallback: string): string => {
  switch (code) {
    case 'crashLog':
      return i18n._(msg`Emptied the crash log after it was reported`)
    case 'tempFolders':
      return i18n._(msg`Removed leftover temporary folders`)
    case 'leftoverModFolder':
      return i18n._(msg`Removed a leftover mod folder`)
    case 'rebuiltModFolder':
      return i18n._(msg`Rebuilt a mod folder from the store`)
    case 'putBackModFolder':
      return i18n._(msg`Put back a mod folder an interrupted install or update left aside`)
    default:
      return fallback
  }
}

const where = (entry: { area: string; profile: string; where: string }): string => {
  if (entry.profile !== '') {
    return `${lowerFirst(i18n._(msg`Profile`))} ${entry.profile}`
  }
  switch (entry.area) {
    case 'dataFolder':
      return lowerFirst(i18n._(msg`Data folder`))
    case 'store':
      return lowerFirst(i18n._(msg`Mod store`))
    case 'profiles':
      return lowerFirst(i18n._(msg`Profiles`))
    default:
      return entry.where
  }
}

async function show() {
  const report = await Take()
  if (report.total <= 0) {
    return
  }
  const lines = (report.entries ?? []).map((entry) => {
    const names = listNames(entry.names ?? [])
    const label = what(entry.code, entry.what)
    const line = entry.count > 1 ? `${label} (${entry.count})` : label
    return names === '' ? `${line}: ${where(entry)}` : `${line}: ${where(entry)}: ${names}`
  })
  useToasts.getState().push({
    kind: 'info',
    title: i18n._(
      msg`Mortar tidied up ${plural({ count: report.total }, { one: '# thing', other: '# things' })}`,
    ),
    detail: lines.join('\n'),
  })
}

// Startup repairs finish about when the window loads: ask once now, and again if they finish later.
export function initTidyReport() {
  Events.On('tidy:report', () => {
    show().catch(reportUnexpected)
  })
  show().catch(reportUnexpected)
  Events.On('profile:unplaced', ({ data }) => {
    useToasts.getState().push({
      kind: 'warning',
      title: i18n._(msg`Could not rebuild a mod folder from the store`),
      body: String(data),
    })
  })
}

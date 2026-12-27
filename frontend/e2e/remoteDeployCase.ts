import type { Page } from '@playwright/test'
import type { Case } from './render-budget.ts'
import type { dialogKit } from './renderDialogs.ts'
import { openGame } from './renderProfile.ts'
import { stubCalls } from './renderStubbed.ts'

const SERVER_SETTINGS = 523_252_337
const REMOTE_SETTINGS = 60_782_312
const PREVIEW_REMOTE = 3_695_516_343

const SERVER_GAME = 'Valheim Dedicated Server'

/** The deploy preview of a dedicated-server catalog game: Launch holds ServerSettings and Deploy to host…. */
export function remoteDeployCases({
  dialog,
  editProfile,
  tabIn,
}: ReturnType<typeof dialogKit>): Case[] {
  const stub = stubCalls({
    [SERVER_SETTINGS]: { clients: 'valheim', clientName: 'Valheim', settings: [] },
    [REMOTE_SETTINGS]: {
      host: 'host.example',
      port: 22,
      protocol: 'sftp',
      username: 'valheim',
      path: '/srv/valheim',
      passwordSet: true,
      pinned: true,
    },
    [PREVIEW_REMOTE]: {
      trust: null,
      plan: {
        uploads: [
          { path: 'BepInEx/plugins/Example/Example.dll', size: 48_128 },
          { path: 'BepInEx/config/example.cfg', size: 512 },
        ],
        removals: ['BepInEx/plugins/Old/Old.dll'],
        unchanged: 31,
      },
    },
  })
  const sections = (p: Page) => p.getByRole('tablist', { name: 'Profile sections' })
  return [
    {
      ...dialog(
        'deploy-to-host',
        async (p: Page) => {
          await p.getByRole('button', { name: 'Deploy to host…', disabled: false }).click()
          await p.getByText(/2 to upload/).waitFor()
        },
        undefined,
        async (p: Page) => {
          await p.route('**/wails/runtime', stub)
          const onServer = p.getByRole('button', { name: `Switch game: ${SERVER_GAME}` })
          if ((await onServer.count()) > 0) {
            await openGame(p, sections(p), SERVER_GAME)
          } else {
            await p.getByRole('button', { name: /^(Switch game|Choose a game)/ }).click()
            const listed = p
              .getByRole('menuitemradio', { name: new RegExp(`^${SERVER_GAME}`) })
              .or(p.getByRole('menuitem', { name: new RegExp(`^${SERVER_GAME}`) }))
            if ((await listed.count()) > 0) {
              await listed.first().click()
              await onServer.or(p.getByRole('heading', { name: /^Set up / })).waitFor()
            } else {
              await p.keyboard.press('Escape')
            }
          }
          if (await p.getByRole('heading', { name: /^Set up / }).isVisible()) {
            await p.keyboard.press('Escape')
            await sections(p).waitFor()
          }
          await editProfile(p)
          await tabIn(p, 'Launch')
          await p
            .getByRole('dialog')
            .last()
            .getByRole('button', { name: /^Server/ })
            .click()
          await p.getByRole('button', { name: 'Deploy to host…', disabled: false }).waitFor()
        },
      ),
      teardown: (p: Page) => p.unroute('**/wails/runtime', stub),
    },
  ]
}

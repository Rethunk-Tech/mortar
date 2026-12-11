import type { Page } from '@playwright/test'
import type { Case } from './render-budget.ts'
import type { dialogKit } from './renderDialogs.ts'
import { stubCalls } from './renderStubbed.ts'

const SERVER_SETTINGS = 523_252_337
const REMOTE_SETTINGS = 60_782_312
const PREVIEW_REMOTE = 3_695_516_343

/** The deploy preview of a dedicated server profile: the open profile is answered as a server with a saved host. */
export function remoteDeployCases({ editProfile, tabIn }: ReturnType<typeof dialogKit>): Case[] {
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
  return [
    {
      name: 'dialog-deploy-to-host',
      setup: async (p: Page) => {
        await p.route('**/wails/runtime', stub)
        await editProfile(p)
        const launch = p
          .getByRole('dialog')
          .last()
          .getByRole('tab', { name: 'Launch', exact: true })
        if ((await launch.count()) > 0) {
          await tabIn(p, 'Launch')
        }
      },
      run: async (p: Page) => {
        await p.getByRole('button', { name: 'Deploy to host…' }).click()
        await p.getByText(/2 to upload/).waitFor()
      },
      teardown: (p: Page) => p.unroute('**/wails/runtime', stub),
    },
  ]
}

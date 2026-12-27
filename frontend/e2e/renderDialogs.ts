import { mkdirSync, writeFileSync } from 'node:fs'
import type { Page, Route } from '@playwright/test'
import { openGameSelect, openSettings, sub } from './app.ts'
import { detailsCases } from './detailsCases.ts'
import { flatpakSdkCases } from './flatpakSdkCase.ts'
import { flowCases } from './flowCases.ts'
import { menuCases } from './menuCases.ts'
import { noProjectCodeCases } from './noProjectCodeCases.ts'
import { remoteDeployCases } from './remoteDeployCase.ts'
import type { Case } from './render-budget.ts'
import type { Helpers } from './renderCases.ts'
import { closeAll, openGame, thunderstoreVisit } from './renderProfile.ts'
import { stubbedCases } from './renderStubbed.ts'
import { stateCases } from './stateCases.ts'
import { refreshFailedCases, swrCases } from './swrCases.ts'
import { uploadDialogCases } from './uploadDialogCase.ts'

const ADOPT_PARENT = '/var/tmp/render-adopt'
// Binding method id of the devsvc Tools call the New mod dialog makes when it opens.
const NEW_MOD_TOOLS = '"methodID":542138650'
const LAN_PEERS = '"methodID":828396362'
const WIZARD_BUDGET = { updates: 3000 }
const TYPING_BUDGET = { updates: 2000 }

/**
 * Every dialog a profile can reach, and every tab, step and view inside one, so the report pictures each for review.
 * Each case is named dialog-…, so MORTAR_RENDER_ONLY=dialog runs only these.
 */
export function dialogKit(h: Helpers) {
  const { toWorkspace, tab } = h

  // The report pictures each case after it ends, so a case closes the dialog the one before it left open.
  const ready = (page: Page) =>
    sub('ready', async () => {
      await closeAll(page)
      await toWorkspace(page)
    })
  const shown = (page: Page) => page.getByRole('dialog').last().waitFor()
  const pick = (page: Page, item: RegExp) => page.getByRole('menuitem', { name: item }).click()
  const button = (page: Page, name: RegExp) => page.getByRole('button', { name }).last().click()
  const inDialog = (page: Page, name: RegExp) =>
    page.getByRole('dialog').last().getByRole('button', { name }).first().click()
  const tabIn = (page: Page, name: string) =>
    page.getByRole('dialog').last().getByRole('tab', { name, exact: true }).click()

  /** A case that opens a dialog (and moves to one of its views), pictured once it shows. */
  // prep runs in the unmeasured setup, so a case can measure one step inside a dialog (a tab) and not its opening.
  const dialog = (
    name: string,
    steps: (page: Page) => Promise<void>,
    budget?: Case['budget'],
    prep?: (page: Page) => Promise<void>,
  ): Case => ({
    name: `dialog-${name}`,
    setup: async (p) => {
      await ready(p)
      await prep?.(p)
    },
    run: async (p) => {
      await steps(p)
      await shown(p)
    },
    ...(budget ? { budget } : {}),
  })

  const profileMenu = async (page: Page, item: RegExp) => {
    await page.getByRole('button', { name: /^Switch profile/ }).click({ button: 'right' })
    await pick(page, item)
  }
  const switcher = async (page: Page, item: RegExp) => {
    await page.getByRole('button', { name: /^Switch profile/ }).click()
    await pick(page, item)
  }
  // Cases that start from Home go there in their setup: switching tabs is the screens' cost, not the dialog's.
  const atHome = (page: Page) => tab(page, 'Home')
  const share = async (page: Page, destination?: RegExp) => {
    await button(page, /^Share…/)
    if (destination) {
      await inDialog(page, destination)
    }
  }
  const { to: toThunderstore, from: fromThunderstore } = thunderstoreVisit(
    { share: (p) => share(p, /^More ways to share/), close: closeAll, home: atHome },
    h.tabs,
  )
  const editProfile = (page: Page) => profileMenu(page, /^Edit profile…/)
  const importStep = async (page: Page, step: RegExp) => {
    await switcher(page, /^Import…/)
    await inDialog(page, step)
  }

  // Develop is measured in Lethal Company, the copied data's game with projects; the run's main game may have no Develop
  // tab, and one the last game switch is still tearing down would mislead a tab check. An open dialog hides the page
  // from role queries, so any an earlier case or the switch left goes first.
  const developTab = async (p: Page) => {
    await closeAll(p)
    await openGame(p, h.tabs(p), 'Lethal Company')
    await closeAll(p)
    await tab(p, 'Develop')
    // A case that reloads can leave another of the game's profiles open; the projects are in the development one.
    const main = p.getByRole('main')
    const project = main.getByRole('button', { name: 'More actions' }).first()
    const elsewhere = main.getByRole('button', { name: 'Open profile' }).first()
    await project.or(elsewhere).first().waitFor()
    if (!(await project.isVisible())) {
      await elsewhere.click()
      await project.waitFor()
    }
  }

  // Everything before the `steps`th Next past New mod's mod step (a code mod): a valid name and description fill it,
  // so the case measures only stepping into the step it names.
  const newModTo = async (p: Page, steps: number) => {
    await developTab(p)
    // Opening the dialog asks for the machine's tools (a slow call), whose answer re-renders the wizard; wait for it so it
    // lands before the measured step, not in its idle watch.
    const tools = p.waitForResponse((r) => r.request().postData()?.includes(NEW_MOD_TOOLS) ?? false)
    await button(p, /^New mod…/)
    await tools
    const box = (name: string) =>
      p.getByRole('dialog').last().getByRole('textbox', { name }).first()
    await box('Mod name').fill('RenderCheck')
    await box('Description').fill('Checks how the wizard looks.')
    await box('Author').fill('Render Check')
    await box('Thunderstore team').fill('RenderCheck')
    await box('Id prefix').fill('com.rendercheck')
    for (let at = 0; at < steps; at++) {
      await inDialog(p, /^Next$/)
    }
  }
  // The first look for computers takes about 2 s; the action ends when it does, so the idle watch is idle.
  const shareNearby = async (p: Page) => {
    await share(p, /^Send to a computer/)
    const dialogBox = p.getByRole('dialog')
    await dialogBox
      .getByText('No Mortar users found nearby')
      .or(dialogBox.getByRole('button', { name: /^Send/ }))
      .first()
      .waitFor()
  }
  return {
    dialog,
    shown,
    shareNearby,
    profileMenu,
    switcher,
    share,
    editProfile,
    toThunderstore,
    fromThunderstore,
    ready,
    importStep,
    pick,
    button,
    inDialog,
    tabIn,
    newModTo,
    atHome,
    tab,
    developTab,
  }
}

// One paired computer and one not, answering lan.Peers in place of the network.
const PEERS = [
  { id: '192.168.1.20:47200', name: 'Desktop', paired: true },
  { id: '192.168.1.21:47200', name: 'Laptop', paired: false },
]
const foundPeers = (route: Route) =>
  route.request().postData()?.includes(LAN_PEERS)
    ? route.fulfill({ contentType: 'application/json', body: JSON.stringify(PEERS) })
    : route.fallback()

// Share's pages, each opened from Home.
function shareCases(kit: ReturnType<typeof dialogKit>): Case[] {
  const { dialog, share, shareNearby, inDialog, atHome, toThunderstore, fromThunderstore } = kit
  const more = async (p: Page, row: RegExp) => {
    await share(p, /^More ways to share/)
    await inDialog(p, row)
  }
  const choose = (p: Page) => share(p, /^Choose what/)
  return [
    dialog('share', (p) => share(p), undefined, atHome),
    dialog('share-linked', (p) => share(p, /^Copy link/), undefined, atHome),
    dialog('share-choose', choose, undefined, atHome),
    dialog(
      'share-included-mods',
      async (p) => {
        await choose(p)
        await inDialog(p, /^Show mods/)
      },
      undefined,
      atHome,
    ),
    dialog(
      'share-left-out',
      async (p) => {
        await choose(p)
        await inDialog(p, /only on this computer|a Nexus Mods page/)
      },
      undefined,
      atHome,
    ),
    dialog('share-more', (p) => share(p, /^More ways to share/), undefined, atHome),
    dialog('share-preview', (p) => more(p, /^Preview/), undefined, atHome),
    {
      ...dialog(
        'share-more-thunderstore',
        (p) => share(p, /^More ways to share/),
        undefined,
        toThunderstore,
      ),
      teardown: fromThunderstore,
    },
    {
      ...dialog('share-modpack', (p) => more(p, /modpack/), undefined, toThunderstore),
      teardown: fromThunderstore,
    },
    // It looks again every 5 s, so one look can land in the watch, and it may find a computer the first did not.
    dialog('share-nearby', shareNearby, { idleCalls: 4, idleUpdates: 100, idleCommits: 3 }, atHome),
    {
      ...dialog(
        'share-nearby-computers',
        shareNearby,
        { idleCalls: 4, idleUpdates: 100, idleCommits: 3 },
        async (p) => {
          await p.route('**/wails/runtime', foundPeers)
          await atHome(p)
        },
      ),
      teardown: (p) => p.unroute('**/wails/runtime', foundPeers),
    },
    dialog('share-mod-list', (p) => more(p, /^Mod list/), undefined, atHome),
    ...['Plain text', 'Discord', 'Thunderstore'].map((format) => {
      const thunderstore = format === 'Thunderstore'
      return {
        ...dialog(
          `share-mod-list-${format.toLowerCase().replace(' ', '-')}`,
          async (p) => {
            await more(p, /^Mod list/)
            await inDialog(p, new RegExp(`^${format}`))
          },
          undefined,
          thunderstore ? toThunderstore : atHome,
        ),
        ...(thunderstore ? { teardown: fromThunderstore } : {}),
      }
    }),
  ]
}

// Home's Tools menu and the Develop tab's New mod wizard, each step measured on its own.
function toolAndWizardCases(kit: ReturnType<typeof dialogKit>): Case[] {
  const { dialog, button, pick, inDialog, tabIn, newModTo, atHome, shown, ready, developTab } = kit
  return [
    dialog(
      'manage-tools',
      async (p) => {
        await button(p, /^Tools/)
        await pick(p, /^Manage tools…/)
      },
      undefined,
      atHome,
    ),
    // Manage tools is open first: the case measures the editor opening over it.
    dialog(
      'tool-editor',
      (p) => inDialog(p, /^Add tool…/),
      undefined,
      async (p) => {
        await atHome(p)
        await button(p, /^Tools/)
        await pick(p, /^Manage tools…/)
      },
    ),
    // Filling the fields and stepping through is one action, so it re-renders the wizard several times over.
    {
      name: 'develop-new-mod',
      // An earlier case's dialog can still cover the header.
      setup: async (p) => {
        await ready(p)
        await developTab(p)
      },
      // The header's button; an empty Develop page offers a second one.
      run: (p) => p.getByRole('button', { name: 'New mod…' }).first().click(),
    },
    {
      name: 'develop-game-code',
      // Game code… is in the header only while the open profile has a project; an earlier case may have opened one
      // without, so this opens the first profile the Develop tab lists a project in.
      setup: async (p) => {
        await developTab(p)
        const game = p.getByRole('button', { name: 'Game code…' })
        if (!(await game.isVisible())) {
          await p.getByRole('button', { name: 'Open profile' }).first().click()
          await developTab(p)
        }
      },
      run: (p) => p.getByRole('button', { name: 'Game code…' }).click(),
    },
    {
      name: 'develop-clone',
      // The add menu opens in setup, so the action is the dialog alone.
      setup: async (p) => {
        await developTab(p)
        await p.getByRole('button', { name: 'More ways to add a mod project' }).click()
      },
      run: (p) => p.getByRole('menuitem', { name: 'Clone from GitHub…' }).click(),
    },
    {
      name: 'develop-adopt',
      // The folder picker is native, so its call is answered with a folder of only an asset bundle; Mortar reads that
      // folder for real and asks what it is.
      setup: async (p) => {
        const folder = `${ADOPT_PARENT}/Wallet-OuterWildsItems`
        mkdirSync(folder, { recursive: true })
        writeFileSync(`${folder}/wallet.bundle`, 'UnityFS')
        await p.route('**/wails/runtime', (route) =>
          route.request().postData()?.includes("Choose the mod project's folder")
            ? route.fulfill({ contentType: 'application/json', body: JSON.stringify(folder) })
            : route.fallback(),
        )
        await developTab(p)
        await p.getByRole('button', { name: 'More ways to add a mod project' }).click()
      },
      run: async (p) => {
        await p.getByRole('menuitem', { name: 'Add a project folder…' }).click()
        await shown(p)
      },
    },
    // The content step without code: the Code tile off, so only content folders are carried.
    {
      ...dialog(
        '',
        (p) =>
          p.getByRole('dialog').last().getByRole('button', { name: 'Code', exact: true }).click(),
        WIZARD_BUDGET,
        (p) => newModTo(p, 1),
      ),
      name: 'develop-new-mod-no-code',
    },
    // A project's Edit dialog, on its Details tab, then its Mods tab.
    {
      ...dialog(
        '',
        (p) => pick(p, /^Edit details…/),
        undefined,
        async (p) => {
          await developTab(p)
          await p.getByRole('main').getByRole('button', { name: 'More actions' }).first().click()
        },
      ),
      name: 'develop-edit-project',
    },
    {
      ...dialog(
        '',
        (p) => tabIn(p, 'Mods'),
        undefined,
        async (p) => {
          await developTab(p)
          await p.getByRole('main').getByRole('button', { name: 'More actions' }).first().click()
          await pick(p, /^Edit details…/)
        },
      ),
      name: 'develop-edit-project-mods',
    },
    ...[
      ['content', 0],
      ['dependencies', 1],
      ['project', 2],
    ].map(([step, n]) => ({
      ...dialog(
        '',
        (p) => inDialog(p, /^Next$/),
        WIZARD_BUDGET,
        (p) => newModTo(p, Number(n)),
      ),
      // Named after the first step's case, so the gallery shows the wizard's steps together.
      name: `develop-new-mod-${step}`,
    })),
    {
      ...dialog(
        '',
        (p) => inDialog(p, /^What this allows$/),
        WIZARD_BUDGET,
        (p) => newModTo(p, 3),
      ),
      name: 'develop-new-mod-licence',
    },
  ]
}

function pairingCases({ dialog, button, inDialog }: ReturnType<typeof dialogKit>): Case[] {
  return [
    dialog('pair-computer', (p) => button(p, /^Pair a computer$/), undefined, openSettings),
    dialog(
      'pair-code',
      async (p) => {
        await button(p, /^Pair a computer$/)
        await inDialog(p, /^Use a code/)
      },
      undefined,
      openSettings,
    ),
  ]
}

function launchCases({
  dialog,
  editProfile,
  inDialog,
  tabIn,
}: ReturnType<typeof dialogKit>): Case[] {
  return [
    ...['Launch'].map((name) =>
      dialog(
        `edit-profile-${name.toLowerCase().replace(' ', '-')}`,
        async (p) => {
          const t = p.getByRole('dialog').last().getByRole('tab', { name, exact: true })
          if ((await t.count()) > 0) {
            await tabIn(p, name)
          }
        },
        undefined,
        editProfile,
      ),
    ),
    ...(['Game folder', 'Launch options', 'Launch presets'] as const).map((name) =>
      dialog(
        `edit-profile-${name.toLowerCase().replace(' ', '-')}`,
        (p) => inDialog(p, new RegExp(`^${name}`)),
        undefined,
        async (p) => {
          await editProfile(p)
          await tabIn(p, 'Launch')
        },
      ),
    ),
  ]
}

export function dialogCases(h: Helpers): Case[] {
  const kit = dialogKit(h)
  const { view, row, typeInto } = h
  const { dialog, profileMenu, switcher, editProfile, importStep, pick, button, inDialog } =
    kit
  return [
    dialog('edit-profile-appearance', editProfile),
    ...launchCases(kit),
    dialog('history', (p) => profileMenu(p, /^History…/)),
    dialog('notifications', (p) => button(p, /^Notifications/)),
    dialog('history-compare', async (p) => {
      await profileMenu(p, /^History…/)
      await inDialog(p, /^Compare two…/)
    }),
    dialog('compare', (p) => profileMenu(p, /^Compare…/)),
    dialog('save-template', (p) => profileMenu(p, /^Save as template…/)),
    dialog('add-saved-group', (p) => profileMenu(p, /^Add a saved group…/)),
    dialog('delete-profile', (p) => profileMenu(p, /^Delete profile/)),
    dialog('new-profile', (p) => switcher(p, /^New profile…/)),
    dialog('import', (p) => switcher(p, /^Import…/)),
    dialog('import-link', (p) => importStep(p, /^Link or code/)),
    dialog('import-manager', (p) => importStep(p, /^Another mod manager/)),
    {
      // Picking another game in the title bar's switcher. The route and every view's game change, so the routes, Home, the
      // title bar and the sidebar redraw for the new game (~1,500); the menu's own open and close is ~150.
      name: 'game-switch',
      budget: { updates: 2000 },
      setup: async (p) => {
        await closeAll(p)
        await openGame(p, h.tabs(p), 'Stardew Valley')
        await h.tab(p, 'Home')
      },
      run: (p) => openGame(p, h.tabs(p), 'Lethal Company'),
    },
    {
      // The run's main game may have no Develop tab, so setup switches to Lethal Company (game switches are measured by
      // their own cases) and the run opens only the tab.
      name: 'develop',
      setup: async (p) => {
        await kit.developTab(p)
        await h.tab(p, 'Home')
      },
      run: async (p) => {
        await h.tab(p, 'Develop')
        await p.getByRole('main').getByRole('button', { name: 'More actions' }).first().waitFor()
      },
    },
    {
      // The grid's cards share one height: the measured-run line shows only in the list.
      name: 'develop-grid',
      setup: kit.developTab,
      run: (p) => p.getByRole('button', { name: 'Grid view' }).click(),
      teardown: (p) => p.getByRole('button', { name: 'List view' }).click(),
    },
    ...shareCases(kit),
    ...toolAndWizardCases(kit),
    ...pairingCases(kit),
    ...stubbedCases(kit),
    ...uploadDialogCases(kit),
    ...remoteDeployCases(kit),
    ...noProjectCodeCases(kit),
    ...flatpakSdkCases(kit),
    ...stateCases(kit, h.tabs, h.tab),
    ...flowCases(kit, h.tabs, h.tab),
    ...swrCases(kit.ready, h.tabs, h.tab),
    ...refreshFailedCases(kit.ready, h.tabs, h.tab),
    ...detailsCases(kit.ready, h.tabs, h.tab),
    ...menuCases(kit, h.tabs),
    // Showing the list and picking a mod is setup: only opening the dialog is measured.
    dialog(
      'mod-also-add',
      (p) =>
        p
          .getByRole('complementary', { name: 'Selected mod' })
          .getByText(/^Also add to…/)
          .click(),
      undefined,
      async (p) => {
        await view(p, 'List view')
        await row(p, 0).click()
      },
    ),
    dialog('report-bug', async (p) => {
      await button(p, /^Mortar menu$/)
      await pick(p, /^Report a bug…/)
    }),
    dialog('suggest-feature', async (p) => {
      await button(p, /^Mortar menu$/)
      await pick(p, /^Suggest a feature…/)
    }),
    dialog(
      'licences',
      (p) => button(p, /^View licences…/),
      undefined,
      async (p) => {
        await openSettings(p)
        await p
          .getByRole('navigation', { name: 'Settings sections' })
          .getByRole('button', { name: 'About', exact: true })
          .click()
      },
    ),
    // Typing twelve characters re-renders the form once per character.
    dialog(
      'add-game-filled',
      (p) => typeInto(p, 'Name', 'Render Check'),
      TYPING_BUDGET,
      // The game library and the dialog opening are setup: only typing the name is measured.
      async (p) => {
        await openGameSelect(p)
        await button(p, /^Add a game…/)
      },
    ),
  ]
}

import type { Page, Route } from '@playwright/test'
import type { Case } from './render-budget.ts'
import { patchCalls, routeGameAs } from './renderCoverage.ts'
import type { dialogKit } from './renderDialogs.ts'

// Backend answers the render data may not produce on its own (a Steam install, a project out of step, a GitHub origin).
const CAN_GET_OLDER_VERSION = 3_208_769_223
const OLDER_VERSION_DEPOTS = 1_490_403_490
const DEPENDENCY_SYNC = 458_110_213
export const UPLOAD_SITES = 858_225_634
const LOAD_ORDER = 3_963_816_757
const PACK = 1_330_956_574
const UPLOAD_GITHUB = 3_405_360_245
const UPLOAD_THUNDERSTORE = 1_056_045_837
const PREVIEW_LINK = 3_537_659_613
const UPDATE_CHECK = 3_749_236_397
const UPDATE_INFO = 3_769_649_439
export const HAS_DECOMPILER = 745_351_519
export const DECOMPILE = 3_650_086_405
export const DECOMPILE_MAPPED = 3_170_822_002

export type Stub = (route: Route) => Promise<void>
/** Answers the named binding calls with the given results; every other call goes on to the server. */
/**
 * Answers the backend with stub, opens the Develop tab and its first project's More actions menu. A project without a
 * released version offers no Upload, and a case that skipped would pass while measuring nothing, so that throws.
 */
export async function openUploadMenu(
  p: Page,
  stub: Stub,
  developTab: (p: Page) => Promise<void>,
): Promise<void> {
  await p.route('**/wails/runtime', stub)
  await developTab(p)
  await p.getByRole('main').getByRole('button', { name: 'More actions' }).first().click()
  if ((await p.getByRole('menuitem', { name: /^Upload v/ }).count()) === 0) {
    throw new Error(
      'the first Develop project offers no Upload; the render data needs a released project',
    )
  }
}

export function stubCalls(answers: Record<number, unknown>): Stub {
  return async (route) => {
    const body = route.request().postData() ?? ''
    for (const [id, result] of Object.entries(answers)) {
      if (body.includes(`"methodID":${id}`)) {
        await route.fulfill({ contentType: 'application/json', body: JSON.stringify(result) })
        return
      }
    }
    await route.fallback()
  }
}

// Release everywhere: the package is stubbed as built, GitHub uploads, Thunderstore is refused and Nexus is not ready.
const releaseEverywhereStub = (extra: Record<number, unknown> = {}) =>
  stubCalls({
    [UPLOAD_SITES]: [
      { id: 'thunderstore', configured: true, ready: true },
      { id: 'nexus', configured: true, ready: false },
      { id: 'github', configured: true, ready: true },
    ],
    [PACK]: { ok: true, zip: '/tmp/render.zip', issues: [] },
    [UPLOAD_GITHUB]: 'https://github.com/example/mod/releases/tag/v1.0.0',
    ...extra,
  })

/** The picture's run: Thunderstore accepts the package too. */
export const releaseEverywhereGoodRun = () =>
  releaseEverywhereStub({
    [UPLOAD_THUNDERSTORE]: 'https://thunderstore.io/c/example/p/Example/Mod/',
  })

function releaseEverywhereCase({ developTab, pick }: ReturnType<typeof dialogKit>): Case {
  const stub = releaseEverywhereStub()
  return {
    name: 'develop-release-everywhere',
    setup: async (p: Page) => {
      await openUploadMenu(p, stub, developTab)
    },
    run: async (p: Page) => {
      await pick(p, /^Upload v/)
      const d = p.getByRole('dialog').last()
      await d.getByRole('button', { name: 'Release everywhere' }).click()
      await d.getByText('Skipped: Not signed in').waitFor()
      await d.getByRole('button', { name: 'Open page' }).waitFor()
    },
    teardown: (p: Page) => p.unroute('**/wails/runtime', stub),
  }
}

/** The start of a BepInEx profile's own load order with one plugin BepInEx would skip for a missing dependency, unplaced. */
export const skippedPluginPatch = () =>
  // The first rows only, so the unplaced row, listed after every placed one, fits in the picture.
  patchCalls<Record<string, unknown>[]>([LOAD_ORDER], (rows) => [
    ...rows.slice(0, 9),
    {
      position: 0,
      id: 'bepinex:ShipLights',
      name: 'Ship Lights',
      version: '1.2.0',
      issues: [
        {
          code: 'skipped',
          message: 'missing dependency LightCore',
          params: { reason: 'missing dependency LightCore' },
        },
      ],
    },
  ])

/** The Load order tab as Baldur's Gate 3 shows it: GustavX, then paks in the profile's order, one with an issue. */
export const loadOrderStub = (withSkipped = false) => {
  const row = (position: number, name: string, over: Record<string, unknown> = {}) => ({
    position,
    id: `folder:uuid-${position}`,
    name,
    version: '1.0.0.0',
    detail: `${name}.pak`,
    ...over,
  })
  const skipped = row(0, 'Bad Version', {
    issues: [
      { code: 'skipped', message: 'version is invalid', params: { reason: 'version is invalid' } },
    ],
  })
  return stubCalls({
    [LOAD_ORDER]: [
      row(1, 'GustavX', { official: true, detail: undefined }),
      row(2, 'Improved UI', { entry: 'improved-ui' }),
      row(3, 'Party Limit Begone', {
        entry: 'party-limit',
        issues: [{ code: 'moduleMissing', message: 'requires Gone', params: { other: 'Gone' } }],
      }),
      row(4, 'Hand-added override'),
      ...(withSkipped ? [skipped] : []),
    ],
  })
}

function loadOrderCase(tab: (page: Page, name: string) => Promise<void>): Case {
  const stub = loadOrderStub(true)
  let bg3: Stub | undefined
  return {
    name: 'load-order-bg3',
    setup: async (p: Page) => {
      await p.route('**/wails/runtime', stub)
      bg3 = await routeGameAs(p, 'baldurs-gate-3')
      await p.reload()
      await tab(p, 'Home')
    },
    run: async (p: Page) => {
      await tab(p, 'Load order')
      await p.getByText('Party Limit Begone', { exact: true }).waitFor()
      const worded = p.getByText(/will not load this/)
      await worded.first().waitFor()
      console.log(
        `load-order-bg3 skipped row renders: ${JSON.stringify(await worded.first().textContent())}`,
      )
    },
    teardown: async (p: Page) => {
      await p.unroute('**/wails/runtime', stub)
      if (bg3) {
        await p.unroute('**/wails/runtime', bg3)
      }
      await p.reload()
    },
  }
}

/** Get an older version with builds Mortar has seen, and the select that lists them open. */
function olderVersionBuildsCase({
  dialog,
  inDialog,
  tabIn,
  editProfile,
  ready,
}: ReturnType<typeof dialogKit>): Case {
  const stub = stubCalls({
    [CAN_GET_OLDER_VERSION]: true,
    [OLDER_VERSION_DEPOTS]: {
      appId: '1966720',
      depots: [{ id: '1966721', manifest: '7081337227611034738', size: 1 }],
      builds: [
        {
          depotId: '1966721',
          manifest: '7081337227611034738',
          buildId: '15012345',
          seen: '2026-10-28',
          current: true,
        },
        {
          depotId: '1966721',
          manifest: '3322110099887766554',
          buildId: '14998877',
          seen: '2026-09-02',
          current: false,
        },
        { depotId: '1966721', manifest: '1122334455667788990', seen: '2026-07-15', current: false },
      ],
    },
  })
  const base = dialog(
    'older-version-builds',
    (p) => inDialog(p, /^Get an older version…/),
    undefined,
    async (p) => {
      await p.route('**/wails/runtime', stub)
      await editProfile(p)
      await tabIn(p, 'Launch')
      await inDialog(p, /^Game folder/)
      await p.getByRole('button', { name: /^Get an older version…/ }).waitFor()
    },
  )
  return {
    ...base,
    run: async (p: Page) => {
      await base.run(p)
      // An open menu hides the dialog from the accessibility tree, so the select opens last.
      await p.getByLabel('Builds Mortar has seen').click()
      await p.getByRole('option').first().waitFor()
    },
    teardown: async (p: Page) => {
      await ready(p)
      await p.unroute('**/wails/runtime', stub)
    },
  }
}

// A staged update: its banner takes room from the page, so the page's foot (the Play button) stays inside the window.
function updateReadyCase(): Case {
  const stub = stubCalls({
    [UPDATE_INFO]: { version: '0.4.0', commit: 'render', off: '' },
    [UPDATE_CHECK]: { version: '9.9.9', staged: true },
  })
  return {
    name: 'update-ready-banner',
    setup: async (p) => {
      await p.route('**/wails/runtime', stub)
      await p.reload()
    },
    run: async (p) => {
      await p.getByRole('button', { name: 'Mortar menu' }).click()
      await p.getByRole('menuitem', { name: /^Check mods and Mortar for updates/ }).click()
      await p.getByRole('button', { name: 'Restart now' }).first().waitFor()
      // The click left the pointer over a tab, which lights it.
      await p.mouse.move(0, 0)
      const overflow = await p.evaluate(() => {
        const page = document.querySelector('main')?.lastElementChild
        return page ? page.getBoundingClientRect().bottom - window.innerHeight : 0
      })
      if (overflow > 1) {
        throw new Error(`the page runs ${overflow}px past the window under the update banner`)
      }
    },
    teardown: async (p) => {
      await p.unroute('**/wails/runtime', stub)
      await p.reload()
    },
  }
}

/** The import preview of a share that carries changed copies: the count in the bar and the folded list of paths. */
function importPreviewChangedFilesCase({ dialog, importStep }: ReturnType<typeof dialogKit>): Case {
  const stub = stubCalls({
    [PREVIEW_LINK]: {
      session: 'render-check',
      name: 'Farm with changed files',
      notes: '',
      settings: 3,
      choices: 0,
      changedFiles: [
        'Mods/mc/mc_settings.cfg',
        'Mods/mc/mc_state.dat',
        'changed/Mods/old/old_settings.cfg',
      ],
      mods: [],
      problems: [],
      signedIn: true,
      premium: false,
      replace: { removeKeys: [], remove: [], keepLocal: [] },
    },
  })
  return {
    ...dialog(
      '',
      async (p) => {
        const link = p.getByRole('textbox', { name: 'Link or code' })
        await link.fill('mortar://render-check')
        await link.press('Enter')
        await p.getByText(/files changed while playing are included/).click()
        await p.getByText('Mods/mc/mc_state.dat').waitFor()
      },
      undefined,
      async (p) => {
        await p.route('**/wails/runtime', stub)
        await importStep(p, /^Link or code/)
      },
    ),
    name: 'import-preview-changed-files',
    teardown: (p: Page) => p.unroute('**/wails/runtime', stub),
  }
}

/** A large Thunderstore share's preview: broken mods listed first and unticked, then downloads, then installed ones. */
function importPreviewBrokenCase({ dialog, importStep }: ReturnType<typeof dialogKit>): Case {
  const names = [
    'HookGenPatcher',
    'FixPluginTypesSerialization',
    'LethalCompany_InputUtils',
    'YourOwnPersonalBoombox',
    'ReservedFlashlightSlot',
    'Motion_Tracker_V2',
    'SCP_Foundation_Suit',
    'LethalLevelLoader',
  ]
  const mods = Array.from({ length: 24 }, (_, i) => ({
    key: `thunderstore:Author${i}-${names[i % names.length]}${i}`,
    site: 'thunderstore',
    name: `${names[i % names.length]}${i >= names.length ? i : ''}`,
    author: `Author${i}`,
    version: '1.0.0',
    state: i % 3 === 0 ? 'download' : 'installed',
    enabled: true,
    reason: '',
    modId: 0,
    fileId: 0,
    repo: '',
    tag: '',
    asset: '',
    pageUrl: i % 2 === 0 ? 'https://thunderstore.io/' : '',
    sizeKb: 120,
    different: false,
    unverified: false,
    ids: [],
  }))
  const problems = Array.from({ length: 4 }, (_, i) => ({
    kind: 'broken',
    key: mods[i * 3].key,
    name: mods[i * 3].name,
    detail: 'Does not work with the current version of the game',
    url: '',
  }))
  const stub = stubCalls({
    [PREVIEW_LINK]: {
      session: 'render-check',
      name: 'Default',
      notes: '',
      settings: 0,
      choices: 0,
      mods,
      problems,
      signedIn: true,
      premium: false,
      replace: { removeKeys: [], remove: [], keepLocal: [] },
    },
  })
  return {
    ...dialog(
      '',
      async (p) => {
        const link = p.getByRole('textbox', { name: 'Link or code' })
        await link.fill('mortar://render-check')
        await link.press('Enter')
        await p.getByRole('heading', { name: '4 have a problem' }).waitFor()
      },
      undefined,
      async (p) => {
        await p.route('**/wails/runtime', stub)
        await importStep(p, /^Link or code/)
      },
    ),
    name: 'import-preview-broken',
    teardown: (p: Page) => p.unroute('**/wails/runtime', stub),
  }
}

// A project card's menu, with the build setting's three rows.
function projectMenuCase({ developTab }: ReturnType<typeof dialogKit>): Case {
  return {
    name: 'develop-project-menu',
    setup: developTab,
    run: async (p: Page) => {
      await p.getByRole('main').getByRole('button', { name: 'More actions' }).first().click()
      await p.getByRole('menuitemcheckbox', { name: 'Use the newest build' }).waitFor()
    },
  }
}

/** Screens the render data may not reach on its own, each with the backend answer that opens it stubbed. */
export function stubbedCases(kit: ReturnType<typeof dialogKit>): Case[] {
  const {
    dialog,
    pick,
    inDialog,
    tabIn,
    editProfile,
    developTab,
    share,
    toThunderstore,
    fromThunderstore,
    tab,
  } = kit
  return [
    updateReadyCase(),
    projectMenuCase(kit),
    importPreviewChangedFilesCase(kit),
    importPreviewBrokenCase(kit),
    // The Mods tab with the project and its development profile disagreeing in all three ways.
    (() => {
      const stub = stubCalls({
        [DEPENDENCY_SYNC]: {
          profile: 'render-check',
          missing: [{ package: 'BepInEx-BepInExPack', version: '5.4.2100', soft: false }],
          undeclared: [{ package: 'Evaisa-LethalLib', version: '0.16.1' }],
          differs: [
            { package: 'Sigurd-CSync', declared: '5.0.0', installed: '5.0.1', soft: false },
          ],
        },
      })
      return {
        ...dialog(
          '',
          async (p) => {
            await tabIn(p, 'Mods')
            await p.getByRole('heading', { name: /^Out of step/ }).waitFor()
          },
          undefined,
          async (p) => {
            await p.route('**/wails/runtime', stub)
            await developTab(p)
            await p.getByRole('main').getByRole('button', { name: 'More actions' }).first().click()
            await pick(p, /^Edit details…/)
          },
        ),
        name: 'develop-dependency-sync',
        teardown: (p: Page) => p.unroute('**/wails/runtime', stub),
      }
    })(),
    // The upload dialog with GitHub among the sites; the menu offers Upload only for a project with a released version,
    // so the case skips itself when the render data's first project has none.
    (() => {
      const stub = stubCalls({
        [UPLOAD_SITES]: [
          { id: 'thunderstore', configured: true, ready: true },
          { id: 'github', configured: true, ready: true },
        ],
      })
      return {
        name: 'develop-upload-github',
        setup: async (p: Page) => {
          await openUploadMenu(p, stub, developTab)
        },
        run: async (p: Page) => {
          await pick(p, /^Upload v/)
          await p.getByRole('dialog').last().getByText('GitHub', { exact: true }).waitFor()
        },
        teardown: (p: Page) => p.unroute('**/wails/runtime', stub),
      }
    })(),
    releaseEverywhereCase(kit),
    // The Launch tab offers the older version only for a Steam install, so the render sandbox's answer is stubbed.
    (() => {
      const stub = stubCalls({ [CAN_GET_OLDER_VERSION]: true })
      return {
        ...dialog(
          'older-version',
          (p) => inDialog(p, /^Get an older version…/),
          undefined,
          async (p) => {
            await p.route('**/wails/runtime', stub)
            await editProfile(p)
            await tabIn(p, 'Launch')
            await inDialog(p, /^Game folder/)
            await p.getByRole('button', { name: /^Get an older version…/ }).waitFor()
          },
        ),
        teardown: (p: Page) => p.unroute('**/wails/runtime', stub),
      }
    })(),
    // The modpack form is open in setup: the case measures the upload dialog opening over it.
    {
      ...dialog(
        'upload-modpack',
        (p) => inDialog(p, /^Upload to Thunderstore…/),
        undefined,
        async (p) => {
          await toThunderstore(p)
          await share(p, /^More ways to share/)
          await inDialog(p, /^Thunderstore modpack/)
          await p.getByRole('button', { name: /^Upload to Thunderstore…/ }).waitFor()
        },
      ),
      teardown: fromThunderstore,
    },
    loadOrderCase(tab),
    olderVersionBuildsCase(kit),
  ]
}

#!/usr/bin/env bun
// A real LAN send of the player's largest Stardew profile between two sandboxed Mortars: pair by code, send from the
// sender's window, accept and import in the receiver's window, then compare what arrived. Both run on this machine's
// network, the receiver stripped of profiles and several hundred store items. Needs a real Mortar data folder
// (selftest.sh --copy-data) and leaves both sandboxes for inspection:
//   bun scripts/lan-e2e.ts [setup|run|destroy|all]   (default all: setup, run, destroy when it passes)
// Neither sandbox holds a Nexus sign-in, so what LAN does not deliver waits in the queue instead of downloading.

// One linear scenario watched from outside the app: it reads top to bottom, and polls a real window.
// biome-ignore-all lint/suspicious/noPlaywrightWaitForTimeout: nothing on screen signals that toasts have settled
// biome-ignore-all lint/complexity/noExcessiveCognitiveComplexity: one linear scenario
// biome-ignore-all lint/complexity/noExcessiveLinesPerFunction: one linear scenario

import { spawn, spawnSync } from 'node:child_process'
import {
  closeSync,
  existsSync,
  mkdirSync,
  openSync,
  readFileSync,
  renameSync,
  rmSync,
  writeFileSync,
} from 'node:fs'
import { join } from 'node:path'
// The root has no Playwright of its own, and naming the package's folder is what knip accepts.
// biome-ignore lint/correctness/useImportExtensions: an added extension reads as an unlisted dependency
import { chromium, type Page } from '../frontend/node_modules/@playwright/test'

const repo = join(import.meta.dir, '..')
const side = (name: string, port: number, lanPort: number) => {
  const root = `/var/tmp/mortar-lan-${name}`
  const home = join(root, 'home')
  return { name, root, home, data: join(home, '.local/share/mortar'), port, lanPort }
}
type Side = ReturnType<typeof side>
const sender = side('send', 9461, 47_711)
const receiver = side('recv', 9462, 47_712)
const pruneCount = 320
const vouchCount = 50

// Output goes to files, never pipes: a sandbox's display and server keep a pipe open long after the command ends.
function run(cmd: string, args: string[], env: NodeJS.ProcessEnv = process.env): string {
  const out = `/var/tmp/mortar-lan-e2e.${process.pid}`
  const [o, e] = [openSync(`${out}.out`, 'w'), openSync(`${out}.err`, 'w')]
  const r = spawnSync(cmd, args, { cwd: repo, env, stdio: ['ignore', o, e], timeout: 180_000 })
  closeSync(o)
  closeSync(e)
  const stdout = readFileSync(`${out}.out`, 'utf8')
  const err = readFileSync(`${out}.err`, 'utf8')
  rmSync(`${out}.out`)
  rmSync(`${out}.err`)
  if (r.status !== 0) {
    const why = r.signal ? `timed out, ${r.signal}` : r.status
    throw new Error(`${cmd} ${args.join(' ')} failed (${why}):\n${stdout}\n${err}`)
  }
  return stdout
}
const selftest = (s: Side, ...args: string[]) =>
  run('scripts/selftest.sh', args, {
    ...process.env,
    MORTAR_SELFTEST_DIR: s.root,
    MORTAR_SELFTEST_PORT: String(s.port),
  })
const cliEnv = (s: Side): NodeJS.ProcessEnv => {
  const env: NodeJS.ProcessEnv = { ...process.env, HOME: s.home }
  env.XDG_DATA_HOME = undefined
  env.XDG_CONFIG_HOME = undefined
  env.XDG_CACHE_HOME = undefined
  return env
}
const cli = (s: Side, ...args: string[]) => run(join(s.root, 'mortar-server'), args, cliEnv(s))

const readJson = (path: string) => JSON.parse(readFileSync(path, 'utf8'))

type Entry = {
  key: string
  source: { kind: string }
  mods: { id: string; version: string }[]
  disabled: string[] | null
}
function profiles(s: Side) {
  const list: { id: string; name: string; entries: Entry[] }[] = JSON.parse(
    cli(s, 'profiles', 'stardew', '--json'),
  )
  return list.map((p) => ({
    id: p.id,
    name: p.name,
    entries: readJson(join(s.data, 'profiles/stardew', p.id, 'profile.json')).entries as Entry[],
  }))
}

// The store keys the big profile holds, the ones a test must see arrive first.
function pickKeys(entries: Entry[], index: Record<string, { fromBackup?: boolean }>): string[] {
  const keys = [...new Set(entries.map((e) => e.key))].filter((k) => index[k] && k !== 'smapi')
  const must = keys.filter(
    (k) => k === 'nexus-22848-121594' || k.startsWith('github-') || index[k]?.fromBackup,
  )
  const rest = keys.filter((k) => !must.includes(k))
  const step = Math.max(1, Math.floor(rest.length / Math.max(1, pruneCount - must.length)))
  return [...must, ...rest.filter((_, i) => i % step === 0)].slice(0, pruneCount)
}

function setup() {
  for (const s of [sender, receiver]) {
    console.log(`setting up ${s.name}`)
    selftest(s, 'start', '--copy-data')
    cli(s, 'settings', 'set', 'lanName', `lan-e2e-${s.name}`)
    cli(s, 'settings', 'set', 'lanPort', String(s.lanPort))
    cli(s, 'settings', 'set', 'notifyModUpdates', 'false')
    selftest(s, 'stop')
  }
  const main = () => {
    const dir = join(sender.data, 'profiles/stardew')
    const all = run('ls', [dir])
      .split('\n')
      .filter((id) => id && existsSync(join(dir, id, 'profile.json')))
      .map((id) => ({ id, ...readJson(join(dir, id, 'profile.json')) }))
    return all.sort((a, b) => b.entries.length - a.entries.length)[0]
  }
  const big = main()

  // Sender: some items only a backup or a peer vouched for.
  const sIndexPath = join(sender.data, 'store/index.json')
  const sIndex = readJson(sIndexPath)
  let vouched = 0
  for (const e of big.entries as Entry[]) {
    const rec = sIndex.stardew[e.key]
    if (vouched < vouchCount && rec && e.source.kind === 'nexus' && !rec.fromBackup) {
      rec.fromBackup = true
      vouched += 1
    }
  }
  writeFileSync(sIndexPath, JSON.stringify(sIndex))

  // Receiver: no profiles, and several hundred store items gone. Moved aside, never deleted.
  const aside = join(receiver.root, 'pruned')
  mkdirSync(join(aside, 'blobs'), { recursive: true })
  renameSync(join(receiver.data, 'profiles/stardew'), join(aside, 'profiles-stardew'))
  const rIndexPath = join(receiver.data, 'store/index.json')
  const rIndex = readJson(rIndexPath)
  const pruned = pickKeys(big.entries, sIndex.stardew)
  const blobs = new Set<string>()
  for (const key of pruned) {
    const blob = rIndex.stardew[key]?.blob
    if (blob) {
      blobs.add(blob)
    }
    delete rIndex.stardew[key]
  }
  for (const game of Object.values(rIndex) as Record<string, { blob?: string }>[]) {
    for (const rec of Object.values(game)) {
      if (rec?.blob) {
        blobs.delete(rec.blob)
      }
    }
  }
  for (const blob of blobs) {
    const from = join(receiver.data, 'store/blobs', blob)
    if (existsSync(from)) {
      renameSync(from, join(aside, 'blobs', blob))
    }
  }
  writeFileSync(rIndexPath, JSON.stringify(rIndex))
  writeFileSync(
    join(receiver.root, 'e2e.json'),
    JSON.stringify({ profile: big.id, pruned, vouched }),
  )
  console.log(`vouched ${vouched} on the sender; pruned ${pruned.length} items on the receiver`)
}

const seen = new Map<string, string[]>()
// Records every toast and alert a window shows, so none is missed between looks.
async function watch(page: Page, name: string) {
  const list: string[] = []
  seen.set(name, list)
  await page.exposeFunction('e2eToast', (text: string) => {
    if (!list.includes(text)) {
      list.push(text)
      console.log(`  [${name} shows] ${text}`)
    }
  })
  await page.addInitScript(() => {
    new MutationObserver(() => {
      for (const el of document.querySelectorAll('[role=alert], .notistack-SnackbarContainer')) {
        const text = (el as HTMLElement).innerText.trim().replace(/\s+/g, ' ')
        if (text) {
          ;(globalThis as unknown as { e2eToast: (t: string) => void }).e2eToast(text)
        }
      }
    }).observe(document, { subtree: true, childList: true, characterData: true })
  })
}

const logLines = (s: Side) =>
  ['mortar.log', '../../../../server.log']
    .map((f) => join(s.data, f))
    .filter(existsSync)
    .flatMap((f) => readFileSync(f, 'utf8').split('\n'))

async function test() {
  const meta: { profile: string; pruned: string[] } = readJson(join(receiver.root, 'e2e.json'))
  for (const s of [sender, receiver]) {
    selftest(s, 'restart')
  }
  const since = Date.now()
  const mark = new Map([sender, receiver].map((s) => [s, logLines(s).length]))
  const source = profiles(sender).find((p) => p.id === meta.profile)
  if (!source) {
    throw new Error('the sender lost its profile')
  }
  const times: [string, number][] = []
  let last = Date.now()
  const phase = (label: string) => {
    times.push([label, (Date.now() - last) / 1000])
    console.log(`${label}: ${times.at(-1)?.[1].toFixed(1)}s`)
    last = Date.now()
  }

  const browser = await chromium.launch()
  const open = async (s: Side) => {
    const page = await browser.newPage({ viewport: { width: 1400, height: 900 } })
    await watch(page, s.name)
    await page.goto(`http://127.0.0.1:${s.port}`)
    return page
  }
  const rPage = await open(receiver)
  const sPage = await open(sender)
  const shots = async (label: string) => {
    for (const [name, page] of [
      ['send', sPage],
      ['recv', rPage],
    ] as const) {
      await page.screenshot({ path: `/var/tmp/mortar-lan-${name}/${label}.png` })
    }
  }
  try {
    // Listening starts on first use, which pairing is.
    const shown = spawn(join(receiver.root, 'mortar-server'), ['lan', 'pair'], {
      env: cliEnv(receiver),
    })
    const code = await new Promise<string>((resolve, reject) => {
      shown.stdout.on('data', (chunk) => {
        const found = /Code: (\S+)/.exec(String(chunk))?.[1]
        if (found) {
          resolve(found)
        }
      })
      shown.on('exit', (status) => reject(new Error(`lan pair ended (${status}) with no code`)))
    })
    cli(sender, 'lan', 'pair', '--code', code, '--peer', `127.0.0.1:${receiver.lanPort}`)
    await new Promise((resolve) => shown.on('exit', resolve))
    phase('pair')

    await sPage.getByRole('tab', { name: 'Home', exact: true }).click()
    await sPage.getByRole('button', { name: 'Share…', exact: true }).click()
    await sPage.getByRole('button', { name: /^Send to a computer/ }).click()
    // Only the sandbox receiver's own row: other people's computers on this network are listed beside it.
    const row = sPage
      .locator('div')
      .filter({ has: sPage.getByText('lan-e2e-recv', { exact: true }) })
      .filter({ has: sPage.getByRole('button', { name: 'Send', exact: true }) })
      .filter({ hasNotText: 'Recent address' })
      .last()
    await row.getByRole('button', { name: 'Send', exact: true }).click({ timeout: 60_000 })
    await rPage.getByRole('button', { name: 'Import as new profile' }).waitFor({ timeout: 120_000 })
    phase('send to offer')
    await shots('offer')

    await rPage.getByRole('button', { name: 'Import as new profile' }).click()
    const importButton = rPage.getByRole('button', { name: /^Import \d+ mods?$/ })
    const failed = rPage.getByRole('button', { name: /retry/i })
    let progressSeen = ''
    for (const deadline = Date.now() + 180_000; ; ) {
      if (await importButton.isVisible()) {
        break
      }
      if ((await failed.isVisible()) || Date.now() > deadline) {
        throw new Error(
          `copy did not finish: ${await rPage.locator('[role=dialog]').allInnerTexts()}`,
        )
      }
      const text = (await rPage.locator('[role=dialog]').allInnerTexts())
        .join(' ')
        .replace(/\s+/g, ' ')
      if (/ of \d+ mods/.test(text) && text !== progressSeen) {
        if (!progressSeen) {
          await shots('copying')
          console.log(`  [recv progress] ${text}`)
          console.log(
            `  [send progress] ${(await sPage.locator('body').innerText()).match(/[^\n]*(cop|send)[^\n]*/gi)?.join(' | ')}`,
          )
        }
        progressSeen = text
      }
      await rPage.waitForTimeout(250)
    }
    console.log(`  [recv progress, last] ${progressSeen}`)
    phase('copy files and preview')
    await shots('preview')
    console.log(
      `  [preview] ${(await rPage.locator('[role=dialog]').innerText()).replace(/\s+/g, ' ').slice(0, 1500)}`,
    )
    console.log(`  [import button] ${await importButton.innerText()}`)
    await importButton.click()
    await importButton.waitFor({ state: 'hidden', timeout: 180_000 })
    phase('import')
    // Both computers must report the comparison: a missing toast here is a failed run.
    const checked = sPage.getByText(/has every mod from|is missing \d+ mods? from/).first()
    await checked.waitFor({ timeout: 180_000 })
    console.log(`  [sender check] ${await checked.innerText()}`)
    // An all-clear goes to the notification list rather than popping up, so read the saved list.
    const heard = await rPage.waitForFunction(
      () =>
        Object.values(localStorage)
          .join()
          .match(/Every mod [^"]* sent is here|mods? from [^"]* (is|are) missing/)?.[0],
      undefined,
      { timeout: 30_000 },
    )
    console.log(`  [receiver check] ${await heard.jsonValue()}`)
    await rPage.waitForTimeout(8000)
    await shots('imported')
    console.log(
      `  [after import] ${(await rPage.locator('body').innerText()).replace(/\s+/g, ' ').slice(0, 800)}`,
    )
    console.log(
      `  [sender after] ${(await sPage.locator('body').innerText()).match(/[^\n]*(cop|sent|left)[^\n]*/gi)?.join(' | ')}`,
    )
  } catch (error) {
    await shots('failure')
    throw error
  } finally {
    await browser.close()
  }

  const problems: string[] = []
  const got = profiles(receiver)
  const made = got.sort((a, b) => b.entries.length - a.entries.length)[0]
  const modsOf = (entries: Entry[]) =>
    entries.flatMap((e) => e.mods.map((m) => `${m.id}@${m.version}`)).sort()
  const want = modsOf(source.entries)
  const have = modsOf(made?.entries ?? [])
  console.log(
    `sender ${source.entries.length} entries / ${want.length} mods; receiver "${made?.name}" ${made?.entries.length} entries / ${have.length} mods`,
  )
  const missing = want.filter((m) => !have.includes(m))
  if (missing.length > 0) {
    problems.push(`${missing.length} mods missing: ${missing.slice(0, 15).join(', ')}`)
  }
  const index = readJson(join(receiver.data, 'store/index.json')).stardew
  const absent = meta.pruned.filter((k) => !index[k])
  if (absent.length > 0) {
    problems.push(`${absent.length} pruned items did not arrive: ${absent.slice(0, 15).join(', ')}`)
  }
  const disabled = (entries: Entry[]) => entries.flatMap((e) => e.disabled ?? []).sort()
  if (made && String(disabled(made.entries)) !== String(disabled(source.entries))) {
    problems.push('the disabled mods differ')
  }
  if (made) {
    const diff = spawnSync(
      'diff',
      [
        '-rq',
        '--no-dereference',
        join(sender.data, 'profiles/stardew', source.id),
        join(receiver.data, 'profiles/stardew', made.id),
      ],
      { encoding: 'utf8', maxBuffer: 1 << 28 },
    )
    const lines = diff.stdout.split('\n').filter(Boolean)
    console.log(`profile folders differ in ${lines.length} places`)
    writeFileSync(join(receiver.root, 'diff.txt'), diff.stdout)
    for (const l of lines.slice(0, 40)) {
      console.log(`  ${l.replaceAll('/var/tmp/mortar-lan-', '')}`)
    }
  }
  for (const [name, list] of seen) {
    for (const text of list) {
      if (/fail|could not|couldn't|error|damaged|no verified/i.test(text)) {
        problems.push(`${name} showed: ${text}`)
      }
    }
  }
  for (const s of [sender, receiver]) {
    const bad = logLines(s)
      .slice(mark.get(s))
      .filter((l) => /level=(WARN|ERROR)|\b(WRN|ERR|WARN|ERROR)\b/.test(l))
    console.log(`${s.name}: ${bad.length} WARN/ERROR log lines`)
    for (const l of bad.slice(0, 30)) {
      console.log(`  ${l.slice(0, 300)}`)
    }
  }
  console.log(`phases: ${times.map(([l, t]) => `${l} ${t.toFixed(1)}s`).join(', ')}`)
  console.log(`total ${((Date.now() - since) / 1000).toFixed(1)}s`)
  if (problems.length > 0) {
    throw new Error(`FAIL\n${problems.join('\n')}`)
  }
  console.log('PASS')
}

const destroy = () => {
  for (const s of [sender, receiver]) {
    if (existsSync(s.root)) {
      selftest(s, 'destroy')
    }
  }
}

const step = process.argv[2] ?? 'all'
if (step === 'destroy') {
  destroy()
} else {
  if (step === 'setup' || step === 'all') {
    destroy()
    setup()
  }
  if (step === 'run' || step === 'all') {
    await test()
  }
  if (step === 'all') {
    destroy()
  }
}

import { type ChildProcess, execFileSync, spawn } from 'node:child_process'
import { chmodSync, writeFileSync } from 'node:fs'
import process from 'node:process'
import { expect, type Page, test } from '@playwright/test'
import { dwell, openSeedFarm } from './app.ts'
import { createProfile, sandboxCli, selftest, serverEnv } from './sandbox.ts'

// A --play start runs its own server on the sandbox's port, so each test stops the shared one and starts its binary again
// after, with the environment it ran with (read from /proc), without the rebuild `selftest.sh start` does.

const dir = process.env.MORTAR_E2E_DIR ?? ''
// Filled once the shared server runs: test files load before the global setup starts it.
let env: Record<string, string> = {}

const EXIT_WAIT_MS = 20_000

// Stands in for SMAPI and the game: writes SMAPI's log as a start does, then runs under SMAPI's process name with
// the profile's arguments for a few seconds, so Mortar sees the game run and close.
const FAKE_GAME = `#!/bin/bash
log="$HOME/.config/StardewValley/ErrorLogs/SMAPI-latest.txt"
mkdir -p "$(dirname "$log")"
printf '[00:00:00 INFO  SMAPI] SMAPI 4.1.10 with Stardew Valley 1.6.15 on Unix\\n[00:00:01 INFO  SMAPI] Loaded 0 mods:\\n' >"$log"
exec -a StardewModdingAPI bash -c 'sleep "$0"; :' 1 "$@"
`

const cli = sandboxCli(
  () => dir,
  () => env,
)

const profileId = (name: string) =>
  (
    cli('profiles', 'stardew')
      .split('\n')
      .find((line) => line.includes(name)) ?? ''
  ).split(/\s+/)[0] ?? ''

let sharedUp = true

/** Brings the shared server back only when a play test left it stopped. */
async function ensureShared(page: Page) {
  if (!sharedUp) {
    await restartShared(page)
  }
}

/** Starts the shared server again from its built binary, detached so init reaps it, and waits until it serves. */
async function restartShared(page: Page) {
  sharedUp = true
  const pid = execFileSync('sh', ['-c', 'nohup ./mortar-server >>server.log 2>&1 & echo $!'], {
    cwd: dir,
    env,
    encoding: 'utf8',
  })
  writeFileSync(`${dir}/server.pid`, pid)
  await served(page)
}

/** Starts the sandbox's binary with args and resolves with its exit code. */
function mortar(args: string[]) {
  const child = spawn(`${dir}/mortar-server`, args, { cwd: dir, env, stdio: 'ignore' })
  return { child, exited: new Promise<number | null>((done) => child.on('exit', done)) }
}

/** Only a process this test started, by its own pid. */
function stop(child: ChildProcess) {
  if (child.exitCode === null && child.signalCode === null && child.pid) {
    process.kill(child.pid, 'SIGTERM')
  }
}

/** Runs `mortar` with a play request for the profile in place of the shared server, which stays stopped until a test that needs it (ensureShared) or afterAll
 * restarts it. Steam shortcuts add --steam-session; desktop shortcuts do not. */
async function playing(
  profile: string,
  check: (exited: Promise<number | null>) => Promise<void>,
  steam = true,
) {
  selftest(dir, 'stop')
  sharedUp = false
  const { child, exited } = mortar([
    `--play=stardew/${profile}`,
    ...(steam ? ['--steam-session'] : []),
  ])
  try {
    await check(exited)
  } finally {
    stop(child)
    // The next play start needs this child's port released.
    await within(exited)
  }
}

const within = <T>(p: Promise<T>) =>
  Promise.race([p, new Promise((r) => setTimeout(r, EXIT_WAIT_MS, 'still running'))])

async function served(page: Page) {
  await expect(async () => {
    await page.goto('/')
  }).toPass({ timeout: 15_000 })
}

// JSON, since the table adds a line under a run that has an error or a cause.
const runs = (): { outcome: string }[] => JSON.parse(cli('runs', 'stardew', fine, '--json')) ?? []

let fine = ''
let blocked = ''

test.beforeAll(async ({ browser }) => {
  env = serverEnv(dir)
  const fake = `${dir}/fake-game.sh`
  writeFileSync(fake, FAKE_GAME)
  chmodSync(fake, 0o755)
  fine = profileId('Deck Play') || createProfile(cli, 'stardew', 'Deck Play') || ''
  blocked = profileId('Seed Farm')
  cli('profile', 'set', 'stardew', fine, 'launchPrefix', fake)
  cli('profile', 'set', 'stardew', fine, 'skipPlayCheck', 'true')
  cli('settings', 'set', '--game', 'stardew', 'defaultLaunchMethod', 'direct')
  // A play request opens its profile only once first-run setup is done, which no other spec may have done yet.
  const page = await browser.newPage()
  await openSeedFarm(page)
  await page.close()
})

test('a Steam session with a blocked profile shows only the pre-Play prompt, and Cancel quits', async ({
  page,
}) => {
  await playing(blocked, async (exited) => {
    await served(page)
    const prompt = page.getByRole('dialog', { name: 'Before you play' })
    await expect(prompt).toBeVisible({ timeout: 15_000 })
    await expect(page.getByRole('button', { name: 'Mortar menu' })).toHaveCount(0)
    await prompt.getByRole('button', { name: 'Cancel' }).click()
    expect(await within(exited)).toBe(0)
  })
})

test('a Steam session with a blocked profile turns into a normal session when the user picks a fix', async ({
  page,
}) => {
  await playing(blocked, async (exited) => {
    await served(page)
    const prompt = page.getByRole('dialog', { name: 'Before you play' })
    await prompt.getByRole('button', { name: 'Open Problems' }).click()
    await expect(page.getByRole('button', { name: 'Mortar menu' })).toBeVisible()
    await expect(page.getByRole('tab', { name: /^Problems/u })).toHaveAttribute(
      'aria-selected',
      'true',
    )
    expect(await Promise.race([exited, Promise.resolve('running')])).toBe('running')
  })
})

test('a Steam session with a fine profile launches the game and exits when it closes', async ({
  page,
}) => {
  await ensureShared(page)
  const before = runs().length
  await playing(fine, async (exited) => {
    await served(page)
    await expect(page.getByRole('dialog')).toHaveCount(0)
    expect(await within(exited)).toBe(0)
  })
  await ensureShared(page)
  const after = runs()
  expect(after.length).toBe(before + 1)
  expect(after[0]?.outcome).toBe('ran')
})

test('a desktop shortcut plays in the full window, where Cancel leaves Mortar open', async ({
  page,
}) => {
  await playing(
    blocked,
    async (exited) => {
      await served(page)
      const prompt = page.getByRole('dialog', { name: 'Before you play' })
      await expect(prompt).toBeVisible({ timeout: 15_000 })
      await prompt.getByRole('button', { name: 'Cancel' }).click()
      await expect(page.getByRole('button', { name: 'Mortar menu' })).toBeVisible()
      expect(await Promise.race([exited, Promise.resolve('running')])).toBe('running')
    },
    false,
  )
})

test('a Steam session sent to a running Mortar lasts until its game closes', async ({ page }) => {
  await ensureShared(page)
  const before = runs().length
  await served(page)
  const { child, exited } = mortar([`--play=stardew/${fine}`, '--steam-session'])
  try {
    expect(await within(exited)).toBe(0)
  } finally {
    stop(child)
  }
  // The run is recorded when the game closes, so a session that only forwarded the request exits before it is.
  expect(runs().length).toBe(before + 1)
})

test('a play request the window already ran does not run again when the window reloads', async ({
  page,
}) => {
  await ensureShared(page)
  const before = runs().length
  await served(page)
  const { child, exited } = mortar([`--play=stardew/${fine}`])
  try {
    expect(await within(exited)).toBe(0)
    await expect.poll(() => runs().length, { timeout: 15_000 }).toBe(before + 1)
    await page.reload()
    await served(page)
    // The stand-in game runs for 1s, so a replayed request would have recorded a second run by now.
    await dwell(page, 4000)
    expect(runs().length).toBe(before + 1)
  } finally {
    stop(child)
  }
})

test.afterAll(async ({ browser }) => {
  const page = await browser.newPage()
  await ensureShared(page)
  await page.close()
})

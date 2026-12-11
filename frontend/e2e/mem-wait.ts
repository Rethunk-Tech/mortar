import type { Page } from '@playwright/test'

// Cap on every wait for evidence of quiet, sized for a loaded machine; past it the run measures anyway.
const SETTLE_MS = 3000
const POLL_MS = 250
const PSS_STEADY_MIB = 1
const DOM_QUIET_MS = 500

/** Waits until two consecutive reads differ by under PSS_STEADY_MIB, at most SETTLE_MS. */
export async function untilSteady(read: () => number): Promise<void> {
  const end = Date.now() + SETTLE_MS
  let last = read()
  while (Date.now() < end) {
    await Bun.sleep(POLL_MS)
    const now = read()
    if (Math.abs(now - last) < PSS_STEADY_MIB) {
      return
    }
    last = now
  }
}

/** Waits until the page's DOM has gone DOM_QUIET_MS without a change, at most SETTLE_MS. */
export async function untilPageQuiet(page: Page): Promise<void> {
  await page.evaluate(
    ([quiet, cap]) =>
      new Promise<void>((done) => {
        let timer = setTimeout(finish, quiet)
        const cut = setTimeout(finish, cap)
        const watch = new MutationObserver(() => {
          clearTimeout(timer)
          timer = setTimeout(finish, quiet)
        })
        watch.observe(document.documentElement, {
          subtree: true,
          childList: true,
          attributes: true,
          characterData: true,
        })
        function finish() {
          watch.disconnect()
          clearTimeout(timer)
          clearTimeout(cut)
          done()
        }
      }),
    [DOM_QUIET_MS, SETTLE_MS],
  )
}

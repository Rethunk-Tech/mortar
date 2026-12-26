import { spawn } from 'node:child_process'
import process from 'node:process'

// Specs mutate one seeded sandbox server, so workers stay at 1 inside a Playwright process. Each shard is its own process
// and therefore its own sandbox (own folder, port and display, see global-setup.ts), so shards run side by side. Two is
// the split of the 49 tests that balances by time (about 60 s each); a third leaves one shard at 50 s.
const SHARDS = 2

// Each line is written as it arrives, so a run killed at its time limit still shows the test that was running.
function runShard(index: number): Promise<number> {
  const prefix = `[${index}/${SHARDS}] `
  const child = spawn(
    'bunx',
    ['playwright', 'test', `--shard=${index}/${SHARDS}`, ...process.argv.slice(2)],
    {
      env: process.env,
    },
  )
  for (const stream of [child.stdout, child.stderr]) {
    stream.setEncoding('utf8')
    let partial = ''
    stream.on('data', (text: string) => {
      const lines = (partial + text).split('\n')
      partial = lines.pop() ?? ''
      for (const line of lines) {
        process.stdout.write(`${prefix}${line}\n`)
      }
    })
    stream.on('end', () => {
      if (partial) {
        process.stdout.write(`${prefix}${partial}\n`)
      }
    })
  }
  // 'close', not 'exit': it fires after both streams have ended, so the last partial line is already written.
  return new Promise((done) =>
    child.on('close', (code) => {
      process.stdout.write(`=== shard ${index}/${SHARDS} (exit ${code ?? 1}) ===\n`)
      done(code ?? 1)
    }),
  )
}

const codes = await Promise.all(Array.from({ length: SHARDS }, (_, i) => runShard(i + 1)))
process.exitCode = codes.some((code) => code !== 0) ? 1 : 0

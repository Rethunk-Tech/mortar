// Resolves every download link on the built site (bun run site) against the GitHub releases it points at, so a renamed
// or missing asset fails here instead of on a visitor's click. The site publish runs it after each release; locally it
// is `bun scripts/site-downloads.ts` (set GH_TOKEN to avoid the anonymous API rate limit).
import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'

const SITE = '_site'
// A data-asset names a file of this repo's release, with the release's version where VERSION stands.
const ASSET_REPO = 'Rethunk-Tech/mortar'
// A download link names a release by tag (releases/download/v1.2.3/) or follows the latest (releases/latest/download/).
const RELEASE_ASSET =
  /^https:\/\/github\.com\/([^/]+\/[^/]+)\/releases\/(?:latest\/download|download\/([^/]+))\/([^/?#]+)$/
const PACKAGE_URL = /https:\/\/mortar\.rethunk\.tech\/packages\/[^\s"'<]+/g
const BREW = /brew install ([\w-]+)\/([\w-]+)\/([\w-]+)/g
const FORMULA_ASSET =
  /url "https:\/\/github\.com\/([^/]+\/[^/]+)\/releases\/download\/([^/]+)\/([^"]+)"\s+sha256 "([0-9a-f]{64})"/g

interface Release {
  tag_name: string
  assets: { name: string; digest?: string | null }[]
}

interface Anchor {
  page: string
  href?: string
  asset?: string
}

function attr(tag: string, name: string): string | undefined {
  return new RegExp(`\\s${name}="([^"]*)"`).exec(tag)?.[1]
}

function anchorsOf(page: string, html: string): Anchor[] {
  return [...html.matchAll(/<a\b[^>]*>/g)].map(([tag]) => ({
    page,
    href: attr(tag, 'href'),
    asset: attr(tag, 'data-asset'),
  }))
}

/** The release an anchor's link names, as repo@tag (tag "latest" for a latest link), and the file in it. */
function linkedAsset(a: Anchor): { key: string; repo: string; name: string } | null {
  const m = a.href ? RELEASE_ASSET.exec(a.href) : null
  return m ? { key: `${m[1]}@${m[2] ?? 'latest'}`, repo: m[1], name: m[3] } : null
}

/** The releases (repo@tag) the anchors need. */
function reposOf(anchors: Anchor[]): string[] {
  const keys = new Set<string>()
  for (const a of anchors) {
    const l = linkedAsset(a)
    if (l) {
      keys.add(l.key)
    } else if (a.asset) {
      keys.add(`${ASSET_REPO}@latest`)
    }
  }
  return [...keys]
}

/** Every anchor whose file is missing from the release its link names, or whose href and data-asset disagree. */
function anchorProblems(anchors: Anchor[], releases: Record<string, Release>): string[] {
  const out: string[] = []
  const has = (key: string, name: string) =>
    releases[key]?.assets.some((x) => x.name === name) ?? false
  for (const a of anchors) {
    const l = linkedAsset(a)
    if (l && !has(l.key, l.name)) {
      out.push(
        `${a.page}: ${a.href} names no asset of ${l.repo} ${releases[l.key]?.tag_name ?? '(no release)'}`,
      )
    }
    if (!a.asset) {
      continue
    }
    const key = l?.repo === ASSET_REPO ? l.key : `${ASSET_REPO}@latest`
    const tag = releases[key]?.tag_name ?? ''
    const name = a.asset.replaceAll('VERSION', tag.replace(/^v/, ''))
    if (!has(key, name)) {
      out.push(`${a.page}: data-asset ${a.asset} is ${name}, which ${ASSET_REPO} ${tag} lacks`)
    }
    if (l && l.name !== name) {
      out.push(`${a.page}: href asset ${l.name} differs from data-asset ${name}`)
    }
  }
  return out
}

function pages(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
    const path = join(dir, e.name)
    if (e.isDirectory()) {
      return e.name === 'vendor' ? [] : pages(path)
    }
    return e.name.endsWith('.html') ? [path] : []
  })
}

const token = process.env.GH_TOKEN ?? process.env.GITHUB_TOKEN
const apiHeaders: Record<string, string> = { Accept: 'application/vnd.github+json' }
if (token) {
  apiHeaders.Authorization = `Bearer ${token}`
}

async function release(repo: string, which: string): Promise<Release | undefined> {
  const res = await fetch(`https://api.github.com/repos/${repo}/releases/${which}`, {
    headers: apiHeaders,
  })
  return res.ok ? ((await res.json()) as Release) : undefined
}

async function packageProblems(text: string): Promise<string[]> {
  const out: string[] = []
  for (const url of new Set(text.match(PACKAGE_URL))) {
    const res = await fetch(url, { method: 'HEAD' })
    if (!res.ok) {
      out.push(`${url} answers ${res.status}`)
    }
  }
  return out
}

/** A Homebrew formula's pinned assets must exist with the digest it pins; the tap bumps itself every six hours, so a
 * formula one release behind is only a warning. */
async function formulaProblems(formula: string, name: string, latest: Record<string, Release>) {
  const out: string[] = []
  const pinned = [...formula.matchAll(FORMULA_ASSET)]
  if (pinned.length === 0) {
    out.push(`brew ${name}: the formula pins no release asset`)
  }
  for (const [, repo, tag, asset, sha] of pinned) {
    const found = (await release(repo, `tags/${tag}`))?.assets.find((x) => x.name === asset)
    if (!found) {
      out.push(`brew ${name}: ${repo} ${tag} has no asset ${asset}`)
    } else if (found.digest && found.digest !== `sha256:${sha}`) {
      out.push(`brew ${name}: ${asset} sha256 ${sha} differs from the release's ${found.digest}`)
    }
    if (latest[repo] && tag !== latest[repo].tag_name) {
      console.warn(`brew ${name} still pins ${tag}; the latest release is ${latest[repo].tag_name}`)
    }
  }
  return out
}

async function brewProblems(text: string, latest: Record<string, Release>): Promise<string[]> {
  const out: string[] = []
  for (const [, owner, tap, name] of text.matchAll(BREW)) {
    const url = `https://raw.githubusercontent.com/${owner}/homebrew-${tap}/HEAD/Formula/${name}.rb`
    const res = await fetch(url)
    if (res.ok) {
      out.push(...(await formulaProblems(await res.text(), name, latest)))
    } else {
      out.push(`brew ${owner}/${tap}/${name}: ${url} answers ${res.status}`)
    }
  }
  return out
}

async function main() {
  const html = Object.fromEntries(pages(SITE).map((p) => [p, readFileSync(p, 'utf8')]))
  const anchors = Object.entries(html).flatMap(([page, body]) => anchorsOf(page, body))
  const releases: Record<string, Release> = {}
  const problems: string[] = []
  for (const key of new Set([...reposOf(anchors), `${ASSET_REPO}@latest`])) {
    const [repo = '', tag = 'latest'] = key.split('@')
    const rel = await release(repo, tag === 'latest' ? 'latest' : `tags/${tag}`)
    if (rel) {
      releases[key] = rel
    } else {
      problems.push(`${repo} has no ${tag} release the API returns`)
    }
  }
  // The site names the version build/config.yml sets, which has no release until its tag publishes; the publish after
  // that release checks the site again, so a main commit ahead of the latest release has nothing to check yet.
  const configured = /^\s+version: "([^"]+)"/m.exec(readFileSync('build/config.yml', 'utf8'))?.[1]
  const released = releases[`${ASSET_REPO}@latest`]?.tag_name.replace(/^v/, '')
  if (configured && released && configured !== released) {
    console.log(
      `site downloads: ${configured} is not released yet (latest is ${released}); checked when it publishes`,
    )
    return
  }
  const all = Object.values(html).join('\n')
  problems.push(
    ...anchorProblems(anchors, releases),
    ...(await packageProblems(all)),
    ...(await brewProblems(
      all,
      Object.fromEntries(
        Object.entries(releases)
          .filter(([k]) => k.endsWith('@latest'))
          .map(([k, v]) => [k.slice(0, -'@latest'.length), v]),
      ),
    )),
  )
  if (problems.length > 0) {
    console.error(problems.join('\n'))
    process.exit(1)
  }
  console.log(
    `site downloads: ${anchors.length} links on ${Object.keys(html).length} pages resolve`,
  )
}

if (import.meta.main) {
  await main()
}

export { anchorProblems, anchorsOf, reposOf }

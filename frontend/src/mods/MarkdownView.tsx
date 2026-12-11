import { Box, Link } from '@mui/material'
import { memo, type ReactNode } from 'react'
import Markdown, { type Components } from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { cachedPictureSrc } from '../browse/pictureSrc.ts'
import { space } from '../theme/density.ts'
import { MONO } from '../theme/theme.ts'
import { openPage } from './menu.ts'

const WEB = /^https?:\/\//i

// Links open in the browser through Mortar rather than navigating the window; anything that is not a web address
// stays plain text.
function MdLink({ href, children }: { href?: string | undefined; children?: ReactNode }) {
  if (!(href && WEB.test(href))) {
    return <span>{children}</span>
  }
  return (
    <Link
      component="button"
      onClick={() => openPage(href)}
      sx={{ font: 'inherit', verticalAlign: 'baseline', textAlign: 'left' }}
    >
      {children}
    </Link>
  )
}

// Pictures load through the on-disk cache and only from the same CDNs Browse thumbnails use.
function MdImage({ src, alt }: { src?: string | undefined; alt?: string | undefined }) {
  const cached = src ? cachedPictureSrc(src) : undefined
  if (!cached) {
    return null
  }
  return (
    <Box component="img" src={cached} alt={alt ?? ''} loading="lazy" referrerPolicy="no-referrer" />
  )
}

const remarkPlugins = [remarkGfm]

const components: Components = {
  a: ({ href, children }) => <MdLink href={href}>{children}</MdLink>,
  img: ({ src, alt }) => <MdImage src={typeof src === 'string' ? src : undefined} alt={alt} />,
}

// MarkdownView renders a mod's README or changelog. react-markdown builds React elements and raw HTML is dropped
// rather than shown as text, so nothing from a mod page reaches the DOM as markup.
export const MarkdownView = memo(function Markup({ source }: { source: string }) {
  return (
    <Box
      sx={{
        fontSize: 'base.fontSize',
        lineHeight: 1.5,
        overflowWrap: 'anywhere',
        '& > :first-of-type': { mt: 0 },
        '& h1, & h2, & h3, & h4, & h5, & h6': {
          fontSize: 'medium.fontSize',
          fontWeight: 700,
          mt: 1.5,
          mb: 0.5,
        },
        '& h1, & h2': { fontSize: 'lead.fontSize' },
        '& p': { my: 0.75 },
        '& ul, & ol': { my: 0.5, pl: space.pad },
        '& li': { my: 0.25 },
        '& img': { maxWidth: '100%', height: 'auto', verticalAlign: 'middle' },
        '& code': {
          fontFamily: MONO,
          fontSize: 'small.fontSize',
          px: 0.5,
          borderRadius: '4px',
          bgcolor: 'var(--mortar-overlay-30)',
        },
        '& pre': {
          p: space.gap,
          borderRadius: '4px',
          overflowX: 'auto',
          bgcolor: 'var(--mortar-overlay-30)',
        },
        '& pre code': { p: 0, bgcolor: 'transparent' },
        '& blockquote': {
          m: 0,
          my: 0.75,
          pl: space.pad,
          borderLeft: '3px solid var(--mortar-hairline)',
          color: 'text.secondary',
        },
        '& hr': { border: 0, borderTop: '1px solid var(--mortar-hairline)', my: 1.5 },
        '& table': { borderCollapse: 'collapse', my: 0.75, display: 'block', overflowX: 'auto' },
        '& th, & td': {
          border: '1px solid var(--mortar-hairline)',
          px: space.gap,
          py: 0.5,
          textAlign: 'left',
        },
      }}
    >
      <Markdown remarkPlugins={remarkPlugins} components={components} skipHtml={true}>
        {source}
      </Markdown>
    </Box>
  )
})

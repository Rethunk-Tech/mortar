import { useLingui } from '@lingui/react/macro'
import { Box, Button, Checkbox, Link, Typography } from '@mui/material'
import { type MouseEvent, type ReactNode, useRef } from 'react'
import type { Mod } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/sharesvc/models.ts'
import { LetterTile } from '../mods/LetterTile.tsx'
import { openPage } from '../mods/menu.ts'
import { space } from '../theme/density.ts'
import { needsCurseForgeKey, needsItchFile } from './logic.ts'

const tileName = {
  fontSize: 'medium.fontSize',
  fontWeight: 600,
  lineHeight: 1.4,
  whiteSpace: 'nowrap',
  overflow: 'hidden',
  textOverflow: 'ellipsis',
  userSelect: 'text',
} as const
const tileDetail = {
  fontSize: 'small.fontSize',
  lineHeight: 1.4,
  color: 'text.secondary',
  userSelect: 'text',
} as const

// The name in full (it wraps rather than cuts off, so it can be copied), opening the mod's page when it has one.
// One line per name, so every tile in a row has the same height; the full name shows on hover.
function TileName({ mod }: { mod: Mod }) {
  if (!mod.pageUrl) {
    return mod.name
  }
  return (
    <Link
      component="button"
      underline="hover"
      color="inherit"
      title={mod.name}
      onClick={(e) => {
        e.stopPropagation()
        openPage(mod.pageUrl)
      }}
      sx={{
        display: 'block',
        maxWidth: '100%',
        overflow: 'hidden',
        textOverflow: 'ellipsis',
        font: 'inherit',
        textAlign: 'left',
        userSelect: 'text',
      }}
    >
      {mod.name}
    </Link>
  )
}

// How far a press may move and still be a click, not a drag selecting the tile's text.
const DRAG_PX = 4

const TILE_PX = 44

/** One mod: its picture, name and detail, with a checkbox when onToggle gives it a choice. */
export function Tile({
  id,
  name,
  mod,
  detail,
  checked = true,
  onToggle,
}: {
  id: string
  name: string
  mod?: Mod | undefined
  detail: ReactNode
  checked?: boolean
  onToggle?: (() => void) | undefined
}) {
  const { t } = useLingui()
  const pressedAt = useRef<{ x: number; y: number } | null>(null)
  const needsPage =
    mod?.pageUrl && (mod.site === 'patreon' || needsItchFile(mod) || needsCurseForgeKey(mod))
  return (
    <Box
      component="li"
      onMouseDown={(e: MouseEvent) => {
        pressedAt.current = { x: e.clientX, y: e.clientY }
      }}
      onClick={
        onToggle
          ? (e: MouseEvent) => {
              // A press dragged across text selects it (a name being copied) and is no toggle; a plain click is one
              // even while text selected earlier is still highlighted.
              const from = pressedAt.current
              if (!from || Math.hypot(e.clientX - from.x, e.clientY - from.y) <= DRAG_PX) {
                onToggle()
              }
            }
          : undefined
      }
      sx={{
        display: 'flex',
        alignItems: 'center',
        gap: 1.5,
        minWidth: 0,
        minHeight: 58,
        px: space.gap,
        py: 0.75,
        borderRadius: '8px',
        cursor: onToggle ? 'pointer' : 'default',
        ...(onToggle ? { '&:hover': { bgcolor: 'var(--mortar-card-hover)' } } : {}),
      }}
    >
      <Box sx={{ display: 'flex', flexShrink: 0, borderRadius: '6px', overflow: 'hidden' }}>
        <LetterTile mod={{ id, name, picture: mod?.icon ?? '' }} size={TILE_PX} />
      </Box>
      <Box sx={{ flex: 1, minWidth: 0 }}>
        <Typography sx={tileName} title={mod?.pageUrl ? undefined : name}>
          {mod ? <TileName mod={mod} /> : <span>{name}</span>}
        </Typography>
        {detail ? <Typography sx={tileDetail}>{detail}</Typography> : null}
      </Box>
      {mod && needsPage ? (
        <Button
          size="small"
          variant="outlined"
          color="inherit"
          onClick={(e) => {
            e.stopPropagation()
            openPage(mod.pageUrl)
          }}
        >
          {mod.site === 'patreon' ? t`Open post` : t`Open page`}
        </Button>
      ) : null}
      {onToggle ? (
        <Checkbox
          size="small"
          checked={checked}
          onChange={onToggle}
          onClick={(e) => e.stopPropagation()}
          slotProps={{ input: { 'aria-label': t`Include ${{ name }}` } }}
        />
      ) : null}
    </Box>
  )
}

/** Mods under one heading that says what happens to them. */
export function ModGroup({
  title,
  hint,
  warn = false,
  wide = false,
  children,
}: {
  title: string
  hint?: string | undefined
  warn?: boolean
  // Room for a sentence under each name.
  wide?: boolean
  children: ReactNode
}) {
  return (
    <Box component="section" sx={{ mb: 2.5 }}>
      <Box sx={{ display: 'flex', alignItems: 'baseline', gap: space.gap, mb: 0.5 }}>
        <Typography
          component="h3"
          sx={{
            fontSize: 'lead.fontSize',
            fontWeight: 600,
            color: warn ? 'warning.main' : 'text.primary',
          }}
        >
          {title}
        </Typography>
        {hint ? (
          <Typography sx={{ fontSize: 'medium.fontSize', color: 'text.secondary' }}>
            {hint}
          </Typography>
        ) : null}
      </Box>
      <Box
        component="ul"
        sx={{
          m: 0,
          mx: -1,
          p: 0,
          listStyle: 'none',
          display: 'grid',
          gridTemplateColumns: `repeat(auto-fill, minmax(min(100%, ${wide ? 400 : 300}px), 1fr))`,
          columnGap: 1.5,
        }}
      >
        {children}
      </Box>
    </Box>
  )
}

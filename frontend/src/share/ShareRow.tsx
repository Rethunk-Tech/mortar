import { Box, ButtonBase, Typography } from '@mui/material'
import { arrowFocus } from '@rethunk/dom-input-nav'
import { ChevronRight } from 'lucide-react'
import type { ReactNode } from 'react'
import { space } from '../theme/density.ts'

const DISABLED_OPACITY = 0.45

const rowSx = {
  display: 'flex',
  alignItems: 'center',
  gap: 2,
  width: '100%',
  minHeight: 64,
  px: 2.25,
  py: 1.5,
  textAlign: 'left',
} as const

function RowText({ title, hint }: { title: string; hint?: string | undefined }) {
  return (
    <Box sx={{ flex: 1, minWidth: 0 }}>
      <Typography sx={{ fontWeight: 600, fontSize: 'lead.fontSize', overflowWrap: 'anywhere' }}>
        {title}
      </Typography>
      {hint ? (
        <Typography sx={{ fontSize: 'medium.fontSize', color: 'text.secondary' }}>
          {hint}
        </Typography>
      ) : null}
    </Box>
  )
}

const RowIcon = ({ children }: { children: ReactNode }) => (
  <Box sx={{ display: 'flex', flexShrink: 0, color: 'var(--mortar-accent-ink)' }}>{children}</Box>
)

/** One page of the Share dialog: a body that scrolls on its own over an optional footer. */
export function SharePage({ children, footer }: { children: ReactNode; footer?: ReactNode }) {
  return (
    <>
      <Box
        sx={{
          display: 'flex',
          flexDirection: 'column',
          flex: 1,
          minHeight: 0,
          overflowY: 'auto',
          gap: space.pad,
          p: 3,
        }}
      >
        {children}
      </Box>
      {footer}
    </>
  )
}

export function ShareRows({ label, children }: { label: string; children: ReactNode }) {
  return (
    <Box
      role="group"
      aria-label={label}
      onKeyDown={(event) => arrowFocus(event, 'button:not(:disabled)')}
      sx={{
        flexShrink: 0,
        overflow: 'hidden',
        borderRadius: '10px',
        border: '1px solid var(--mortar-hairline-12)',
        bgcolor: 'var(--mortar-overlay-30)',
        '& > * + *': { borderTop: '1px solid var(--mortar-hairline-12)' },
      }}
    >
      {children}
    </Box>
  )
}

/** A row that is one button; `opens` marks one that leads to another page. */
export function ShareRow({
  icon,
  title,
  hint,
  value,
  autoFocus = false,
  opens = false,
  disabled = false,
  onClick,
}: {
  icon?: ReactNode
  title: string
  hint?: string
  /** What is set now, shown before the chevron. */
  value?: string
  autoFocus?: boolean
  opens?: boolean
  disabled?: boolean
  onClick: () => void
}) {
  return (
    <ButtonBase
      autoFocus={autoFocus}
      disabled={disabled}
      onClick={onClick}
      sx={{
        ...rowSx,
        opacity: disabled ? DISABLED_OPACITY : 1,
        '&:hover, &:focus-visible': { bgcolor: 'var(--mortar-card-hover)' },
      }}
    >
      {icon ? <RowIcon>{icon}</RowIcon> : null}
      <RowText title={title} hint={hint} />
      {value ? (
        <Typography noWrap={true} sx={{ maxWidth: '50%', color: 'text.secondary' }}>
          {value}
        </Typography>
      ) : null}
      {opens ? <ChevronRight size={20} aria-hidden={true} /> : null}
    </ButtonBase>
  )
}

/** A row that names something, with its own buttons on the right. */
export function ShareItem({
  icon,
  title,
  hint,
  children,
}: {
  icon?: ReactNode
  title: string
  hint?: string
  children?: ReactNode
}) {
  return (
    <Box sx={rowSx}>
      {icon ? <RowIcon>{icon}</RowIcon> : null}
      <RowText title={title} hint={hint} />
      {children}
    </Box>
  )
}

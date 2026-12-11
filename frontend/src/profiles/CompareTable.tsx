import { useLingui } from '@lingui/react/macro'
import { Box, ButtonBase, Checkbox, Typography } from '@mui/material'
import { ChevronDown, ChevronRight } from 'lucide-react'
import { memo, useState } from 'react'
import type { Profile } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/profile/models.ts'
import { sourceLabel } from '../brand/sources/sourceLabel.ts'
import { Tooltip } from '../shell/Tooltip.tsx'
import { space } from '../theme/density.ts'
import type { CompareGroup, CompareRow, CompareSide } from './compare.ts'
import { compareOpen } from './compareOpen.ts'

const ARROW = '→'
const MISSING = '—'

function openRow(row: CompareRow, profileA: Profile, profileB: Profile) {
  if (row.a) {
    return compareOpen(profileA, row.a)
  }
  return row.b ? compareOpen(profileB, row.b) : undefined
}

const COLUMNS = '22px minmax(0,1fr) 110px 24px 110px'

export function CompareHeader({ aName, bName }: { aName: string; bName: string }) {
  const { t } = useLingui()
  const cell = {
    fontSize: 'tiny.fontSize',
    fontWeight: 700,
    letterSpacing: '0.08em',
    color: 'text.secondary',
    textTransform: 'uppercase',
  } as const
  return (
    <Box sx={{ display: 'grid', gridTemplateColumns: COLUMNS, gap: space.gap, px: 0.5, pb: 0.75 }}>
      <span />
      <Typography sx={cell}>{t`Mod`}</Typography>
      <Typography noWrap={true} sx={{ ...cell, textAlign: 'right' }}>
        {aName}
      </Typography>
      <span />
      <Typography noWrap={true} sx={cell}>
        {bName}
      </Typography>
    </Box>
  )
}

// Memoised with a boolean `checked` and a stable `onToggle`, so one click redraws one row.
function Row({
  row,
  profileA,
  profileB,
  checked,
  onToggle,
  disabled,
}: {
  row: CompareRow
  profileA: Profile
  profileB: Profile
  checked: boolean
  onToggle: (row: CompareRow) => void
  disabled: boolean
}) {
  const { t } = useLingui()
  const opener = openRow(row, profileA, profileB)
  const cellText = (side: CompareSide | null, other: Profile) => {
    if (!side) {
      return (
        <Tooltip title={t`Not in ${{ name: other.name }}`} describeChild={true}>
          <span>{MISSING}</span>
        </Tooltip>
      )
    }
    if (row.kind === 'enabled') {
      return side.enabled ? t`Enabled` : t`Disabled`
    }
    return row.kind === 'source' ? sourceLabel(side.source.kind) : side.version
  }
  return (
    <Box
      sx={{
        display: 'grid',
        gridTemplateColumns: COLUMNS,
        gap: space.gap,
        alignItems: 'center',
        height: 38,
        px: 0.5,
        borderTop: 1,
        borderColor: 'divider',
      }}
    >
      {row.kind === 'identical' ? (
        <span />
      ) : (
        <Checkbox
          size="small"
          sx={{ p: 0 }}
          checked={checked}
          disabled={disabled}
          onChange={() => onToggle(row)}
          slotProps={{ input: { 'aria-label': row.name } }}
        />
      )}
      <Typography
        noWrap={true}
        title={row.name}
        sx={{
          fontSize: 'medium.fontSize',
          cursor: 'pointer',
          '&:hover': { textDecoration: 'underline' },
        }}
        {...opener}
      >
        {row.name}
      </Typography>
      <Typography
        noWrap={true}
        color="text.secondary"
        sx={{ textAlign: 'right', fontSize: 'medium.fontSize' }}
      >
        {cellText(row.a, profileA)}
      </Typography>
      <Typography color="text.secondary" sx={{ textAlign: 'center' }}>
        {ARROW}
      </Typography>
      <Typography noWrap={true} sx={{ fontSize: 'medium.fontSize' }}>
        {cellText(row.b, profileB)}
      </Typography>
    </Box>
  )
}
const CompareRowView = memo(Row)

export function CompareGroupView({
  group,
  title,
  profileA,
  profileB,
  isChecked,
  onToggle,
  disabled,
}: {
  group: CompareGroup
  title: string
  profileA: Profile
  profileB: Profile
  isChecked: (row: CompareRow) => boolean
  onToggle: (row: CompareRow) => void
  disabled: boolean
}) {
  const [open, setOpen] = useState(true)
  const Chevron = open ? ChevronDown : ChevronRight
  return (
    <Box>
      <ButtonBase
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
        sx={{
          display: 'flex',
          alignItems: 'center',
          gap: space.gap,
          height: space.row,
          width: 1,
          justifyContent: 'flex-start',
          font: 'inherit',
          fontWeight: 600,
        }}
      >
        <Chevron size={14} aria-hidden={true} />
        {title}
        <Typography component="span" color="text.secondary" sx={{ fontWeight: 400 }}>
          {group.rows.length}
        </Typography>
      </ButtonBase>
      {open
        ? group.rows.map((row) => (
            <CompareRowView
              key={row.id}
              row={row}
              profileA={profileA}
              profileB={profileB}
              checked={isChecked(row)}
              onToggle={onToggle}
              disabled={disabled}
            />
          ))
        : null}
    </Box>
  )
}

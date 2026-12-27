import { useLingui } from '@lingui/react/macro'
import { Box, Button, Checkbox, CircularProgress, FormControlLabel } from '@mui/material'
import { TriangleAlert } from 'lucide-react'
import type { ReactNode } from 'react'
import { space } from '../../theme/density.ts'
import { AppDialog, DialogFooter } from './AppDialog.tsx'

type ConfirmationTone = 'neutral' | 'warning' | 'danger'

/**
 * Asks before an action: the title is the question, the body says what happens.
 * The action's button names the action ("Delete profile"), never "OK"; one that deletes, discards or overwrites
 * the player's work is red and Cancel takes focus, so a stray Enter loses nothing.
 */
export function ConfirmationDialog({
  open,
  tone = 'neutral',
  title,
  body,
  confirmLabel,
  cancelLabel,
  busy = false,
  confirmDisabled = false,
  fieldFocus = false,
  checkbox,
  onConfirm,
  onCancel,
  children,
}: {
  open: boolean
  tone?: ConfirmationTone
  title: ReactNode
  body?: ReactNode
  confirmLabel: ReactNode
  cancelLabel?: ReactNode
  busy?: boolean
  confirmDisabled?: boolean | undefined
  // The body holds a field that takes initial focus instead of a button.
  fieldFocus?: boolean
  checkbox?: { label: string; checked: boolean; onChange: (on: boolean) => void }
  onConfirm: () => void
  onCancel: () => void
  // More than the body can say: a choice, a field, a list to review.
  children?: ReactNode
}) {
  const { t } = useLingui()
  // A closed confirmation draws nothing, so the screen that holds it does not repaint a dialog tree on every render.
  if (!open) {
    return null
  }
  return (
    <AppDialog
      open={open}
      onClose={busy ? () => undefined : onCancel}
      closable={false}
      size="xs"
      plain={true}
      title={
        tone === 'warning' ? (
          <Box component="span" sx={{ display: 'flex', gap: space.gap }}>
            <Box component="span" sx={{ color: 'warning.main', flexShrink: 0, display: 'flex' }}>
              <TriangleAlert size={20} />
            </Box>
            <span>{title}</span>
          </Box>
        ) : (
          title
        )
      }
      subtitle={body}
      footer={
        <DialogFooter>
          <Button onClick={onCancel} disabled={busy} autoFocus={!fieldFocus && tone === 'danger'}>
            {cancelLabel ?? t`Cancel`}
          </Button>
          <Button
            variant="contained"
            color={tone === 'danger' ? 'error' : 'primary'}
            onClick={onConfirm}
            disabled={busy || confirmDisabled}
            autoFocus={!fieldFocus && tone !== 'danger'}
            startIcon={busy ? <CircularProgress size={14} color="inherit" /> : null}
          >
            {confirmLabel}
          </Button>
        </DialogFooter>
      }
    >
      {children || checkbox ? (
        <>
          {checkbox ? (
            <FormControlLabel
              control={
                <Checkbox
                  size="small"
                  checked={checkbox.checked}
                  onChange={(_, on) => checkbox.onChange(on)}
                />
              }
              label={checkbox.label}
            />
          ) : null}
          {children}
        </>
      ) : null}
    </AppDialog>
  )
}

import { useLingui } from '@lingui/react/macro'
import { Box, Button, CircularProgress, OutlinedInput, styled, TextField } from '@mui/material'
import { CircleAlert } from 'lucide-react'
import { type FocusEvent, type KeyboardEvent, type ReactNode, useId } from 'react'
import { space } from '../../theme/density.ts'
import { useDiscardGuard } from '../useDiscardGuard.tsx'
import { AppDialog, DialogFooter, type DialogSize } from './AppDialog.tsx'
import { labelIdOf } from './fieldLabel.ts'

const MULTILINE_ROWS = 3
const TABBED_HEIGHT = 'min(600px, calc(100% - 64px))'

/**
 * A dialog that edits something: Enter submits, Esc or Cancel with unsaved changes asks first, and while the form
 * cannot be submitted the footer says why instead of a button that stays mute.
 */
export function FormDialog({
  open,
  onClose,
  title,
  subtitle,
  icon,
  size = 'md',
  submitLabel,
  issue = '',
  dirty,
  busy = false,
  onSubmit,
  onBack,
  onLeavePage,
  closeButton = false,
  tabs,
  children,
}: {
  open: boolean
  onClose: () => void
  title: ReactNode
  subtitle?: ReactNode
  icon?: ReactNode
  size?: DialogSize
  submitLabel: string
  // The first thing that keeps the form from being submitted; empty when it can be.
  issue?: string
  dirty: boolean
  busy?: boolean
  onSubmit: () => void
  // A step back, for a form in steps: shown between Cancel and the submit button.
  onBack?: (() => void) | undefined
  // Set while a page of the form is open: an arrow in the header, and Esc, lead back out of it.
  onLeavePage?: (() => void) | undefined
  // An X in the header in place of the footer's Cancel.
  closeButton?: boolean
  tabs?: ReactNode
  children: ReactNode
}) {
  const { t } = useLingui()
  const guard = useDiscardGuard(dirty, onClose)
  const blocked = busy || issue !== ''
  const formId = useId()
  return (
    <AppDialog
      open={open}
      onClose={busy ? () => undefined : guard.request}
      title={title}
      subtitle={subtitle}
      icon={icon}
      size={size}
      tabs={tabs}
      // Tabs differ in length: a steady height keeps the tab bar still while the body scrolls.
      onBack={onLeavePage}
      height={tabs || onLeavePage ? TABBED_HEIGHT : undefined}
      closeButton={closeButton}
      footer={
        <DialogFooter
          aside={
            issue ? (
              <span className="app-dialog-issue">
                <CircleAlert size={14} aria-hidden={true} />
                {issue}
              </span>
            ) : null
          }
        >
          {closeButton ? null : (
            <Button type="button" onClick={guard.request} disabled={busy}>
              {t`Cancel`}
            </Button>
          )}
          {onBack ? (
            <Button type="button" onClick={onBack} disabled={busy}>
              {t`Back`}
            </Button>
          ) : null}
          <Button
            type="submit"
            form={formId}
            variant="contained"
            disabled={blocked}
            startIcon={busy ? <CircularProgress size={14} color="inherit" /> : null}
          >
            {submitLabel}
          </Button>
        </DialogFooter>
      }
    >
      <form
        id={formId}
        className="app-dialog-form"
        noValidate={true}
        onSubmit={(e) => {
          e.preventDefault()
          if (!blocked) {
            onSubmit()
          }
        }}
      >
        {children}
      </form>
      {guard.dialog}
    </AppDialog>
  )
}

const sectionSx = {
  display: 'flex',
  flexDirection: 'column',
  gap: 2,
  '& + &': { borderTop: '1px solid var(--mortar-hairline-muted)', pt: 3 },
  '& > header > h3': { m: 0, fontSize: 'lead.fontSize', fontWeight: 600 },
  '& > header > h3 > .count': {
    ml: 1,
    fontSize: 'base.fontSize',
    fontWeight: 400,
    color: 'text.secondary',
  },
  '& > header > p': { m: 0, mt: 0.25, fontSize: 'medium.fontSize', color: 'text.secondary' },
} as const
const SectionRoot = styled('section')({})

/** A group of related fields under a heading, set off from the group before it by a rule. */
export function FormSection({
  title,
  description,
  count,
  children,
}: {
  title: string
  description?: string
  /** How many items the section holds, shown beside the title as Problems does. */
  count?: number
  children: ReactNode
}) {
  return (
    <SectionRoot sx={sectionSx}>
      <header>
        <h3>
          {title}
          {count === undefined ? null : <span className="count">{count}</span>}
        </h3>
        {description ? <p>{description}</p> : null}
      </header>
      {children}
    </SectionRoot>
  )
}

/** Two short fields of equal width side by side; anything longer gets its own row. */
export function FieldRow({
  children,
  columns = '1fr 1fr',
}: {
  children: ReactNode
  columns?: string
}) {
  return <Box sx={{ display: 'grid', gridTemplateColumns: columns, gap: 2 }}>{children}</Box>
}

/**
 * One field: its label above it, never inside the border; a hint under it that an error replaces; and a counter beside
 * the label when the value has a length limit.
 */
// The parts are plain elements styled from the root: a field redraws on every keystroke (its counter), and each Box or
// Typography is three components more to redraw.
const fieldSx = {
  minWidth: 0,
  '& > .field-label': {
    display: 'flex',
    justifyContent: 'space-between',
    gap: space.gap,
    fontSize: 'medium.fontSize',
    fontWeight: 500,
    mb: 0.75,
  },
  '& .field-counter': { color: 'text.secondary', fontWeight: 400 },
  '& > .field-note': { m: 0, mt: 0.75, fontSize: 'small.fontSize', color: 'text.secondary' },
  '& > .field-error': { color: 'error.main' },
} as const
const FieldRoot = styled('div')({})

export function Field({
  label,
  hint,
  error,
  errorDetails,
  counter,
  children,
  htmlFor,
}: {
  label: string
  hint?: ReactNode | undefined
  error?: string | undefined
  /** The cause, shown as the error's tooltip. */
  errorDetails?: string | undefined
  counter?: string
  children: ReactNode
  htmlFor?: string
}) {
  return (
    <FieldRoot sx={fieldSx}>
      <label
        className="field-label"
        htmlFor={htmlFor}
        id={htmlFor ? labelIdOf(htmlFor) : undefined}
      >
        <span>{label}</span>
        {counter ? <span className="field-counter">{counter}</span> : null}
      </label>
      {children}
      {error || hint ? (
        <p
          className={error ? 'field-note field-error' : 'field-note'}
          title={error ? errorDetails : undefined}
        >
          {error || hint}
        </p>
      ) : null}
    </FieldRoot>
  )
}

/** A text field in a Field: label above, the value's limit counted beside the label. */
export function TextInput({
  label,
  value,
  onChange,
  hint,
  error,
  errorDetails,
  maxLength,
  multiline = false,
  placeholder,
  autoFocus = false,
  disabled = false,
  type,
  autoComplete,
  selectOnFocus = false,
  onBlur,
  onEnter,
}: {
  label: string
  value: string
  onChange: (v: string) => void
  hint?: ReactNode
  error?: string | undefined
  errorDetails?: string | undefined
  maxLength?: number
  multiline?: boolean
  placeholder?: string | undefined
  autoFocus?: boolean
  disabled?: boolean
  type?: 'text' | 'password' | 'date' | 'number'
  autoComplete?: string
  selectOnFocus?: boolean
  onBlur?: () => void
  onEnter?: () => void
}) {
  const id = useId()
  return (
    <Field
      label={label}
      hint={hint}
      error={error}
      errorDetails={errorDetails}
      htmlFor={id}
      counter={maxLength ? `${value.length}/${maxLength}` : ''}
    >
      {/* The input alone: Field draws the label and note, so TextField's FormControl would only add more to redraw on
          every keystroke. */}
      <OutlinedInput
        id={id}
        type={type}
        {...(autoComplete === undefined ? {} : { autoComplete })}
        {...(selectOnFocus
          ? {
              onFocus: (e: FocusEvent<HTMLInputElement | HTMLTextAreaElement>) => e.target.select(),
            }
          : {})}
        {...(onBlur === undefined ? {} : { onBlur })}
        {...(onEnter === undefined
          ? {}
          : { onKeyDown: (e: KeyboardEvent) => e.key === 'Enter' && onEnter() })}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        fullWidth={true}
        size="small"
        multiline={multiline}
        minRows={multiline ? MULTILINE_ROWS : undefined}
        placeholder={placeholder}
        autoFocus={autoFocus}
        disabled={disabled}
        error={Boolean(error)}
        slotProps={maxLength === undefined ? undefined : { input: { maxLength } }}
      />
    </Field>
  )
}

/** A dropdown in a Field: label above, never in the border. */
export function SelectField({
  label,
  value,
  onChange,
  hint,
  error,
  disabled = false,
  displayEmpty = false,
  children,
}: {
  label: string
  value: string
  onChange: (v: string) => void
  hint?: ReactNode | undefined
  error?: string | undefined
  disabled?: boolean
  // Shows the empty value's item (a "Use default" choice) instead of a blank field.
  displayEmpty?: boolean
  children: ReactNode
}) {
  const id = useId()
  return (
    <Field label={label} htmlFor={id} hint={hint} error={error}>
      <TextField
        id={id}
        select={true}
        size="small"
        fullWidth={true}
        disabled={disabled}
        error={Boolean(error)}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        slotProps={{ select: { displayEmpty, labelId: labelIdOf(id) } }}
      >
        {children}
      </TextField>
    </Field>
  )
}

/** A value the form works out from the others, shown where it lands and not editable. */
export function DerivedValue({
  label,
  value,
  hint,
}: {
  label: string
  value: string
  hint?: ReactNode
}) {
  return (
    <Field label={label} hint={hint}>
      <Box
        sx={{
          px: 1.5,
          py: 1,
          borderRadius: '6px',
          bgcolor: 'var(--mortar-raised)',
          fontFamily: 'monospace',
          fontSize: 'medium.fontSize',
          overflowWrap: 'anywhere',
        }}
      >
        {value}
      </Box>
    </Field>
  )
}

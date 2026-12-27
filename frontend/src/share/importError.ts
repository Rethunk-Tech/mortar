import { msg } from '@lingui/core/macro'
import { GALE, R2MODMAN } from '../brand/productNames.ts'
import { sourceLabel } from '../brand/sources/sourceLabel.ts'
import { i18n } from '../i18n/index.ts'
import { errorDetails, errorKind } from '../toasts/errorKind.ts'
import { errorMessage } from '../toasts/report.ts'

// What went wrong with the link, code or file the import dialog was given, said about that input.
export function importErrorMessage(e: unknown): string {
  switch (errorKind(e)) {
    case 'invalid':
      return i18n._(
        msg`Mortar does not recognise this. Paste a Mortar link, a ${{ source: sourceLabel('nexus') }} collection, or an ${{ manager: R2MODMAN }} or ${{ otherManager: GALE }} code.`,
      )
    case 'damaged':
      return i18n._(
        msg`Mortar cannot read this. Check that the whole link, code or file came through.`,
      )
    case 'not_found':
      return i18n._(
        msg`Nothing was found for that link or code. Codes expire, so ask for a new one.`,
      )
    default:
      return errorMessage(e)
  }
}

// A failed import is not about the pasted text, so it names the cause, which the player can act on or report.
export function runErrorMessage(e: unknown): string {
  const cause = errorDetails(e)
  return i18n._(msg`Could not import: ${cause}`)
}

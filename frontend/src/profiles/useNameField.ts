import { useEffect, useState } from 'react'
import type { InlineError } from '../toasts/report.ts'

// The Edit profile form's name and the message the store gave when it refused it; both reset each time the form opens.
export function useNameField(current: string, open: boolean) {
  const [name, setValue] = useState(current)
  const [nameError, setNameError] = useState<InlineError | null>(null)
  useEffect(() => {
    if (open) {
      setValue(current)
      setNameError(null)
    }
  }, [open, current])
  // Typing clears the refusal it answers.
  const setName = (value: string) => {
    setNameError(null)
    setValue(value)
  }
  return { name, setName, nameError, setNameError }
}

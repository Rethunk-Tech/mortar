import { CancelError, type CancellablePromise } from '@wailsio/runtime'
import { create } from 'zustand'

export type BackupKind = 'backup' | 'restore'

export const useBackupRun = create<{ kind: BackupKind | null; cancel: () => void }>(() => ({
  kind: null,
  cancel: () => undefined,
}))

// Runs a backup or restore under the progress dialog; null means the player cancelled it.
export async function runBackup<T>(
  kind: BackupKind,
  call: CancellablePromise<T>,
): Promise<T | null> {
  useBackupRun.setState({
    kind,
    cancel: () => {
      call.cancel()
    },
  })
  try {
    return await call
  } catch (e) {
    if (e instanceof CancelError) {
      return null
    }
    throw e
  } finally {
    useBackupRun.setState({ kind: null })
  }
}

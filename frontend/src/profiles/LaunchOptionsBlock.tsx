import { useLingui } from '@lingui/react/macro'
import { Box, Button, Typography } from '@mui/material'
import { System } from '@wailsio/runtime'
import { useState } from 'react'
import { TestLaunchWith } from '../../bindings/github.com/Rethunk-Tech/mortar/internal/launchsvc/service.ts'
import { STEAM } from '../brand/productNames.ts'
import { useGameBusy } from '../launch/store.ts'
import { DisabledReason } from '../shell/DisabledReason.tsx'
import { TextInput } from '../shell/dialog/FormDialog.tsx'
import { space } from '../theme/density.ts'
import { type InlineError, inlineError } from '../toasts/report.ts'
import { usePending } from '../toasts/usePending.ts'
import { LaunchPreview } from './LaunchPreview.tsx'

type LaunchError = ({ field: 'options' | 'settings' } & InlineError) | null

function TestLaunchRow({
  gameId,
  profileId,
  launchOptions,
  launchPrefix,
  launchEnv,
}: {
  gameId: string
  profileId: string
  launchOptions: string
  launchPrefix: string
  launchEnv: string
}) {
  const { t } = useLingui()
  const playing = useGameBusy()
  const [busy, run] = usePending()
  const [result, setResult] = useState('')
  const [cause, setCause] = useState('')
  return (
    <Box
      sx={{
        mt: space.gap,
        mb: space.gap,
        display: 'flex',
        alignItems: 'center',
        gap: space.gap,
        flexWrap: 'wrap',
      }}
    >
      <DisabledReason title={t`Stop the game to test a launch.`} disabled={playing}>
        <Button
          variant="outlined"
          disabled={!(gameId && !playing && !busy)}
          onClick={() => {
            setResult('')
            setCause('')
            run(async () => {
              try {
                const outcome = await TestLaunchWith(
                  gameId,
                  profileId,
                  launchOptions,
                  launchPrefix,
                  launchEnv,
                )
                if (outcome.reachedTitle) {
                  setResult(t`Reached the title screen`)
                  return
                }
                setResult(t`Crashed: ${{ cause: outcome.cause }}`)
              } catch (error) {
                const failed = inlineError(error)
                setResult(failed.message)
                setCause(failed.details)
              }
            })
          }}
        >{t`Test launch`}</Button>
      </DisabledReason>
      <Typography
        sx={{ fontSize: 'base.fontSize', color: 'text.secondary' }}
      >{t`Uses the options shown`}</Typography>
      {result ? (
        <Typography
          sx={{ fontSize: 'base.fontSize', color: 'text.secondary', mt: space.gap }}
          title={cause}
        >
          {result}
        </Typography>
      ) : null}
    </Box>
  )
}

function LaunchOptionsBlock({
  gameId,
  profileId,
  launchOptions,
  onLaunchOptions,
  launchPrefix,
  onLaunchPrefix,
  launchEnv,
  onLaunchEnv,
  launchError,
  onLaunchError,
}: {
  gameId: string
  profileId: string
  launchOptions: string
  onLaunchOptions: (value: string) => void
  launchPrefix: string
  onLaunchPrefix: (value: string) => void
  launchEnv: string
  onLaunchEnv: (value: string) => void
  launchError: LaunchError
  onLaunchError: (value: LaunchError) => void
}) {
  const { t } = useLingui()
  const edit = (set: (value: string) => void) => (v: string) => {
    set(v)
    onLaunchError(null)
  }
  return (
    <>
      <TextInput
        label={t`Arguments`}
        value={launchOptions}
        onChange={edit(onLaunchOptions)}
        {...(launchError?.field === 'options'
          ? { error: launchError.message, errorDetails: launchError.details }
          : {})}
        hint={t`Extra launch arguments for this profile. Mortar already adds the ones the mod loader needs.`}
      />
      {/* Windows launches ignore a prefix, so there is nothing to set there. */}
      {System.IsWindows() ? null : (
        <TextInput
          label={t`Launch prefix`}
          value={launchPrefix}
          onChange={edit(onLaunchPrefix)}
          hint={t`Prefix for direct launches only (for example, gamemoderun mangohud).`}
        />
      )}
      <TextInput
        label={t`Launch environment`}
        value={launchEnv}
        multiline={true}
        onChange={edit(onLaunchEnv)}
        {...(launchError?.field === 'settings'
          ? { error: launchError.message, errorDetails: launchError.details }
          : {})}
        hint={t`One VAR=value per line, for direct launches only; ${{ launcher: STEAM }} launches ignore them.`}
      />
      <LaunchPreview
        gameId={gameId}
        profileId={profileId}
        options={launchOptions}
        prefix={launchPrefix}
        env={launchEnv}
      />
      <TestLaunchRow
        gameId={gameId}
        profileId={profileId}
        launchOptions={launchOptions}
        launchPrefix={launchPrefix}
        launchEnv={launchEnv}
      />
    </>
  )
}

export { LaunchOptionsBlock }

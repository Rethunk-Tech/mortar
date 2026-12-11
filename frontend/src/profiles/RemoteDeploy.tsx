import { useLingui } from '@lingui/react/macro'
import { Box, Button, LinearProgress, MenuItem, Typography } from '@mui/material'
import { useLoaded } from '@rethunk/react-load-hooks'
import { Events } from '@wailsio/runtime'
import { useEffect, useState } from 'react'
import type {
  RemoteForm,
  RemoteOutcome,
  RemoteTrust,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/packsvc/models.ts'
import {
  DeployRemote,
  PreviewRemote,
  RemoteSettings,
  SetRemoteSettings,
  TestRemote,
  TrustRemote,
} from '../../bindings/github.com/Rethunk-Tech/mortar/internal/packsvc/service.ts'
import { formatBytes } from '../i18n/bytes.ts'
import { AppDialog, DialogFooter } from '../shell/dialog/AppDialog.tsx'
import { ConfirmationDialog } from '../shell/dialog/ConfirmationDialog.tsx'
import { FormSection, SelectField, TextInput } from '../shell/dialog/FormDialog.tsx'
import { space } from '../theme/density.ts'
import { reportUnexpected } from '../toasts/report.ts'

const DEFAULT_PORT = { sftp: '22', ftps: '21' } as const

const PROTOCOLS = [
  { id: 'sftp', name: 'SFTP' },
  { id: 'ftps', name: 'FTPS' },
]

type Plan = RemoteOutcome['plan']

function FileList({ title, rows }: { title: string; rows: { path: string; note?: string }[] }) {
  const { t } = useLingui()
  const [open, setOpen] = useState(false)
  if (rows.length === 0) {
    return null
  }
  return (
    <Box>
      <Button size="small" aria-expanded={open} onClick={() => setOpen(!open)}>
        {open ? t`Hide ${title}` : t`Show ${title}`}
      </Button>
      {open ? (
        <Box component="ul" sx={{ m: 0, pl: 3, maxHeight: 200, overflow: 'auto' }}>
          {rows.map((r) => (
            <li key={r.path}>
              <Typography component="span" sx={{ fontSize: 'small.fontSize' }}>
                {r.path}
                {r.note ? ` (${r.note})` : ''}
              </Typography>
            </li>
          ))}
        </Box>
      ) : null}
    </Box>
  )
}

/** The key or certificate a host showed, for the player to accept or refuse. */
function TrustDialog({
  trust,
  onAccept,
  onCancel,
}: {
  trust: RemoteTrust | null
  onAccept: () => void
  onCancel: () => void
}) {
  const { t } = useLingui()
  return (
    <ConfirmationDialog
      open={trust !== null}
      tone={trust?.changed ? 'danger' : 'warning'}
      title={trust?.changed ? t`The host's key changed` : t`Trust this host?`}
      body={
        trust?.changed
          ? t`The host shows a different key than the one you trusted. Trust it only if you changed the host or its provider did.`
          : t`Check this fingerprint with your host before you trust it.`
      }
      confirmLabel={trust?.changed ? t`Trust the new key` : t`Trust host`}
      onConfirm={onAccept}
      onCancel={onCancel}
    >
      <Typography sx={{ fontFamily: 'monospace', wordBreak: 'break-all' }}>
        {trust?.fingerprint}
      </Typography>
    </ConfirmationDialog>
  )
}

type Phase = 'loading' | 'ready' | 'deploying' | 'done'

/** Shows what a deploy would upload and remove, then deploys. */
function DeployDialog({
  gameId,
  profileId,
  onClose,
  onTrust,
}: {
  gameId: string
  profileId: string
  onClose: () => void
  onTrust: (trust: RemoteTrust, retry: () => void) => void
}) {
  const { t } = useLingui()
  const [phase, setPhase] = useState<Phase>('loading')
  const [plan, setPlan] = useState<Plan | null>(null)
  const [error, setError] = useState('')
  const [progress, setProgress] = useState<{ done: number; total: number; path: string } | null>(
    null,
  )
  const settle = (o: RemoteOutcome, next: Phase, retry: () => void) => {
    if (o.trust) {
      onClose()
      onTrust(o.trust, retry)
      return
    }
    setPlan(o.plan)
    setPhase(next)
  }
  const fail = (e: unknown) => {
    setError(e instanceof Error ? e.message : String(e))
    setPhase('ready')
  }
  useEffect(
    () =>
      Events.On('remotedeploy:progress', (e) =>
        setProgress(e.data as NonNullable<typeof progress>),
      ),
    [],
  )
  const load = () => {
    setPhase('loading')
    PreviewRemote(gameId, profileId)
      .then((o) => settle(o, 'ready', load))
      .catch(fail)
  }
  // biome-ignore lint/correctness/useExhaustiveDependencies: one preview per opened dialog
  useEffect(load, [])
  const uploads = plan?.uploads ?? []
  const removals = plan?.removals ?? []
  const bytes = uploads.reduce((n, f) => n + f.size, 0)
  const deploy = () => {
    setPhase('deploying')
    setProgress(null)
    setError('')
    DeployRemote(gameId, profileId)
      .then((o) => settle(o, 'done', deploy))
      .catch(fail)
  }
  return (
    <AppDialog
      open={true}
      onClose={phase === 'deploying' ? () => undefined : onClose}
      title={t`Deploy to host`}
      subtitle={t`Copies this profile to the remote folder.`}
      footer={
        <DialogFooter aside={null}>
          <Button onClick={onClose} disabled={phase === 'deploying'}>
            {phase === 'done' ? t`Close` : t`Cancel`}
          </Button>
          {phase === 'done' ? null : (
            <Button
              variant="contained"
              disabled={phase !== 'ready' || plan === null}
              onClick={deploy}
            >
              {t`Deploy`}
            </Button>
          )}
        </DialogFooter>
      }
    >
      <Box sx={{ display: 'flex', flexDirection: 'column', gap: space.gap }}>
        {phase === 'loading' ? <LinearProgress /> : null}
        {phase === 'deploying' ? (
          <>
            <LinearProgress
              variant={progress ? 'determinate' : 'indeterminate'}
              value={progress && progress.total > 0 ? (100 * progress.done) / progress.total : 0}
            />
            {progress ? (
              <Typography sx={{ fontSize: 'small.fontSize', wordBreak: 'break-all' }}>
                {t`${{ done: progress.done }} of ${{ total: progress.total }}: ${{ path: progress.path }}`}
              </Typography>
            ) : null}
          </>
        ) : null}
        {error ? <Typography color="error">{error}</Typography> : null}
        {plan === null ? null : (
          <>
            <Typography>
              {phase === 'done'
                ? t`Uploaded ${{ count: uploads.length }} files (${{ size: formatBytes(bytes) }}), removed ${{ removed: removals.length }}, left ${{ unchanged: plan.unchanged }} unchanged.`
                : t`${{ count: uploads.length }} to upload (${{ size: formatBytes(bytes) }}), ${{ removed: removals.length }} to remove, ${{ unchanged: plan.unchanged }} unchanged.`}
            </Typography>
            <FileList
              title={t`files to upload`}
              rows={uploads.map((f) => ({ path: f.path, note: formatBytes(f.size) }))}
            />
            <FileList title={t`files to remove`} rows={removals.map((path) => ({ path }))} />
          </>
        )}
      </Box>
    </AppDialog>
  )
}

/** The remote host of a dedicated server profile, with a connection test and the deploy. */
export function RemoteHostSection({ gameId, profileId }: { gameId: string; profileId: string }) {
  const { data: form, reload } = useLoaded(
    () => RemoteSettings(gameId, profileId),
    [gameId, profileId],
    null,
    reportUnexpected,
  )
  if (!form) {
    return null
  }
  return (
    <RemoteHostForm key={`${form.host}:${form.pinned}`} {...{ gameId, profileId, form, reload }} />
  )
}

function RemoteHostForm({
  gameId,
  profileId,
  form,
  reload,
}: {
  gameId: string
  profileId: string
  form: RemoteForm
  reload: () => void
}) {
  const { t } = useLingui()
  const [host, setHost] = useState(form.host)
  const [protocol, setProtocol] = useState(form.protocol || 'sftp')
  const [port, setPort] = useState(form.port ? String(form.port) : '')
  const [username, setUsername] = useState(form.username)
  const [path, setPath] = useState(form.path)
  const [password, setPassword] = useState('')
  const [status, setStatus] = useState('')
  const [deploying, setDeploying] = useState(false)
  const [trust, setTrust] = useState<{ trust: RemoteTrust; retry: () => void } | null>(null)
  const portNumber = Number(port || DEFAULT_PORT[protocol as 'sftp' | 'ftps'])
  const complete = host !== '' && path !== '' && Number.isInteger(portNumber) && portNumber > 0
  const saved =
    host === form.host &&
    protocol === form.protocol &&
    portNumber === form.port &&
    username === form.username &&
    path === form.path &&
    password === ''
  const save = () =>
    SetRemoteSettings(gameId, profileId, {
      host,
      port: portNumber,
      protocol,
      username,
      path,
      password,
    })
      .then(() => {
        setPassword('')
        reload()
      })
      .catch(reportUnexpected)
  const test = () => {
    setStatus('')
    TestRemote(gameId, profileId)
      .then((o) => {
        if (o.trust) {
          setTrust({ trust: o.trust, retry: test })
        } else {
          setStatus(t`Connected.`)
        }
      })
      .catch((e) => setStatus(e instanceof Error ? e.message : String(e)))
  }
  const accept = () => {
    if (!trust) {
      return
    }
    const { trust: asked, retry } = trust
    setTrust(null)
    TrustRemote(gameId, profileId, asked.fingerprint)
      .then(() => {
        reload()
        retry()
      })
      .catch(reportUnexpected)
  }
  return (
    <FormSection
      title={t`Remote host`}
      description={t`Deploy this profile to a rented or remote server over SFTP or FTPS. The password stays in your keyring.`}
    >
      <SelectField
        label={t`Protocol`}
        value={protocol}
        onChange={(v) => {
          setProtocol(v)
          setPort('')
        }}
      >
        {PROTOCOLS.map((p) => (
          <MenuItem key={p.id} value={p.id}>
            {p.name}
          </MenuItem>
        ))}
      </SelectField>
      <TextInput label={t`Host`} value={host} onChange={setHost} />
      <TextInput
        label={t`Port`}
        value={port}
        placeholder={DEFAULT_PORT[protocol as 'sftp' | 'ftps']}
        onChange={setPort}
      />
      <TextInput label={t`User name`} value={username} onChange={setUsername} />
      <TextInput
        label={t`Password`}
        type="password"
        autoComplete="off"
        value={password}
        placeholder={form.passwordSet ? t`Saved. Type to change it.` : undefined}
        onChange={setPassword}
      />
      <TextInput label={t`Folder on the host`} value={path} onChange={setPath} />
      <Box sx={{ display: 'flex', gap: space.gap, alignItems: 'center' }}>
        <Button disabled={saved || !complete} onClick={save}>
          {t`Save`}
        </Button>
        <Button disabled={!(saved && complete)} onClick={test}>
          {t`Test connection`}
        </Button>
        <Button disabled={!(saved && complete)} onClick={() => setDeploying(true)}>
          {t`Deploy to host…`}
        </Button>
      </Box>
      {status ? (
        <Typography sx={{ fontSize: 'small.fontSize', color: 'text.secondary' }}>
          {status}
        </Typography>
      ) : null}
      {deploying ? (
        <DeployDialog
          gameId={gameId}
          profileId={profileId}
          onClose={() => setDeploying(false)}
          onTrust={(asked, retry) =>
            setTrust({
              trust: asked,
              retry: () => {
                setDeploying(true)
                retry()
              },
            })
          }
        />
      ) : null}
      <TrustDialog trust={trust?.trust ?? null} onAccept={accept} onCancel={() => setTrust(null)} />
    </FormSection>
  )
}

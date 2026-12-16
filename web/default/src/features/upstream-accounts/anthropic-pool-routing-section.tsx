/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.
*/
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { cn } from '@/lib/utils'
import { Badge } from '@/components/ui/badge'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from '@/components/ui/field'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { listUpstreamPoolMembers } from './api'
import type { UpstreamAccountPoolMember } from './types'

export type ClaudeClientLimitMode = 'off' | 'header_only' | 'header_and_body'
export type ClaudeNonMessagesPolicy = 'allow' | 'redirect' | 'reject'
export type ClaudePoolAccountRole = 'strict' | 'general' | 'redirect_only'

export type ClaudeTrafficRoutingDraft = {
  clientLimitMode: ClaudeClientLimitMode
  allowedClients: string[]
  nonMessagesPolicy: ClaudeNonMessagesPolicy
  probeRedirectEnabled: boolean
  probeFallbackToStrict: boolean
  sessionMetadata: boolean
  accountRoles: Record<string, ClaudePoolAccountRole>
}

export const CLAUDE_CLIENT_OPTIONS = [
  { value: 'cli', labelKey: 'Claude Code CLI' },
  { value: 'claude-desktop-3p', labelKey: 'Claude Desktop Code' },
  { value: 'local-agent', labelKey: 'Claude Desktop Local Agent' },
  {
    value: 'claude-desktop-electron',
    labelKey: 'Claude Desktop Electron probe',
  },
  { value: 'claude-vscode', labelKey: 'Claude VSCode' },
] as const

export const DEFAULT_CLAUDE_ALLOWED_CLIENTS: string[] =
  CLAUDE_CLIENT_OPTIONS.map((item) => item.value)

export function defaultClaudeTrafficRoutingDraft(): ClaudeTrafficRoutingDraft {
  return {
    clientLimitMode: 'off',
    allowedClients: [...DEFAULT_CLAUDE_ALLOWED_CLIENTS],
    nonMessagesPolicy: 'allow',
    probeRedirectEnabled: false,
    probeFallbackToStrict: false,
    sessionMetadata: false,
    accountRoles: {},
  }
}

export function parseClaudeTrafficRoutingDraft(
  raw: unknown
): ClaudeTrafficRoutingDraft {
  const defaults = defaultClaudeTrafficRoutingDraft()
  if (!raw || typeof raw !== 'object') {
    return defaults
  }
  const obj = raw as Record<string, unknown>
  const modeRaw =
    typeof obj.client_limit_mode === 'string'
      ? obj.client_limit_mode.trim().toLowerCase()
      : 'off'
  const clientLimitMode: ClaudeClientLimitMode =
    modeRaw === 'header_only' || modeRaw === 'header_and_body' ? modeRaw : 'off'

  const validClientSet = new Set<string>(DEFAULT_CLAUDE_ALLOWED_CLIENTS)
  const allowedClients = Array.isArray(obj.allowed_clients)
    ? obj.allowed_clients.filter(
        (item): item is string =>
          typeof item === 'string' && validClientSet.has(item)
      )
    : []

  const policyRaw =
    typeof obj.non_messages_policy === 'string'
      ? obj.non_messages_policy.trim().toLowerCase()
      : 'allow'
  const nonMessagesPolicy: ClaudeNonMessagesPolicy =
    policyRaw === 'redirect' || policyRaw === 'reject' ? policyRaw : 'allow'

  const accountRoles: Record<string, ClaudePoolAccountRole> = {}
  if (obj.account_roles && typeof obj.account_roles === 'object') {
    for (const [key, val] of Object.entries(
      obj.account_roles as Record<string, unknown>
    )) {
      if (!/^\d+$/.test(key)) continue
      const role = typeof val === 'string' ? val.trim().toLowerCase() : ''
      if (
        role === 'strict' ||
        role === 'general' ||
        role === 'redirect_only'
      ) {
        accountRoles[key] = role
      }
    }
  }

  return {
    clientLimitMode,
    allowedClients:
      allowedClients.length > 0
        ? allowedClients
        : [...DEFAULT_CLAUDE_ALLOWED_CLIENTS],
    nonMessagesPolicy,
    probeRedirectEnabled: obj.probe_redirect_enabled === true,
    probeFallbackToStrict: obj.probe_fallback_to_strict === true,
    sessionMetadata: obj.session_metadata === true,
    accountRoles,
  }
}

export function serializeClaudeTrafficRouting(
  draft: ClaudeTrafficRoutingDraft
): Record<string, unknown> {
  const accountRoles: Record<string, ClaudePoolAccountRole> = {}
  for (const [id, role] of Object.entries(draft.accountRoles)) {
    if (!/^\d+$/.test(id)) continue
    accountRoles[id] = role
  }
  return {
    client_limit_mode: draft.clientLimitMode,
    allowed_clients:
      draft.clientLimitMode === 'off'
        ? draft.allowedClients
        : draft.allowedClients.length > 0
          ? draft.allowedClients
          : [...DEFAULT_CLAUDE_ALLOWED_CLIENTS],
    non_messages_policy: draft.nonMessagesPolicy,
    probe_redirect_enabled: draft.probeRedirectEnabled,
    probe_fallback_to_strict:
      draft.probeRedirectEnabled && draft.probeFallbackToStrict,
    session_metadata: draft.sessionMetadata,
    account_roles: accountRoles,
  }
}

type AnthropicPoolRoutingSectionProps = {
  poolId?: number
  open: boolean
  value: ClaudeTrafficRoutingDraft
  onChange: (next: ClaudeTrafficRoutingDraft) => void
}

export function AnthropicPoolRoutingSection({
  poolId,
  open,
  value,
  onChange,
}: AnthropicPoolRoutingSectionProps) {
  const { t } = useTranslation()

  const membersQuery = useQuery({
    queryKey: ['upstream-account-pools', poolId, 'members'],
    queryFn: async () => {
      if (!poolId) return [] as UpstreamAccountPoolMember[]
      const res = await listUpstreamPoolMembers(poolId)
      return res.success && Array.isArray(res.data) ? res.data : []
    },
    enabled: open && Boolean(poolId),
  })

  const members = membersQuery.data ?? []

  const clientLimitModeItems = [
    { value: 'off', label: t('Disabled (allow all clients)') },
    {
      value: 'header_only',
      label: t('Header whitelist (recommended, zero auxiliary false positives)'),
    },
    {
      value: 'header_and_body',
      label: t('Header + lightweight body anti-spoofing'),
    },
  ]

  const nonMessagesPolicyItems = [
    { value: 'allow', label: t('Allow (no restriction)') },
    {
      value: 'redirect',
      label: t('Redirect to general/redirect accounts'),
    },
    { value: 'reject', label: t('Reject with HTTP 400') },
  ]

  const accountRoleItems = [
    { value: 'strict', label: t('Official clients only (strict)') },
    { value: 'general', label: t('General (redirect + fallback)') },
    { value: 'redirect_only', label: t('Redirect & probes only') },
  ]

  const toggleAllowedClient = (clientKey: string) => {
    const exists = value.allowedClients.includes(clientKey)
    const nextClients = exists
      ? value.allowedClients.filter((item) => item !== clientKey)
      : [...value.allowedClients, clientKey]
    onChange({ ...value, allowedClients: nextClients })
  }

  const setAccountRole = (accountId: number, role: ClaudePoolAccountRole) => {
    onChange({
      ...value,
      accountRoles: {
        ...value.accountRoles,
        [String(accountId)]: role,
      },
    })
  }

  return (
    <>
      <FieldSet>
        <FieldLegend>{t('Claude traffic rules')}</FieldLegend>
        <FieldGroup>
          <Field>
            <FieldLabel>{t('Client restriction mode')}</FieldLabel>
            <Select
              items={clientLimitModeItems}
              value={value.clientLimitMode}
              onValueChange={(nextMode) => {
                const mode = nextMode as ClaudeClientLimitMode
                onChange({
                  ...value,
                  clientLimitMode: mode,
                  allowedClients:
                    mode !== 'off' && value.allowedClients.length === 0
                      ? [...DEFAULT_CLAUDE_ALLOWED_CLIENTS]
                      : value.allowedClients,
                })
              }}
            >
              <SelectTrigger className='w-full'>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {clientLimitModeItems.map((item) => (
                    <SelectItem key={item.value} value={item.value}>
                      {item.label}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </Field>

          {value.clientLimitMode !== 'off' && (
            <Field>
              <FieldLabel>{t('Allowed official clients')}</FieldLabel>
              <div className='flex flex-wrap gap-2'>
                {CLAUDE_CLIENT_OPTIONS.map((client) => {
                  const checked = value.allowedClients.includes(client.value)
                  return (
                    <label
                      key={client.value}
                      className={cn(
                        'inline-flex cursor-pointer items-center gap-2 rounded-md border px-2.5 py-1.5 text-xs transition-colors',
                        checked
                          ? 'border-primary/60 bg-primary/5 text-foreground'
                          : 'border-border bg-background text-muted-foreground hover:bg-muted/40'
                      )}
                    >
                      <Checkbox
                        checked={checked}
                        onCheckedChange={() =>
                          toggleAllowedClient(client.value)
                        }
                      />
                      <span>{t(client.labelKey)}</span>
                    </label>
                  )
                })}
              </div>
              <FieldDescription>
                {t(
                  'Non-whitelisted clients are routed to Redirect-only or General accounts, and rejected with HTTP 403 if none are available. They never hit Official-clients-only accounts.'
                )}
              </FieldDescription>
            </Field>
          )}

          <Field>
            <FieldLabel>{t('Non-/v1/messages requests')}</FieldLabel>
            <Select
              items={nonMessagesPolicyItems}
              value={value.nonMessagesPolicy}
              onValueChange={(nextPolicy) =>
                onChange({
                  ...value,
                  nonMessagesPolicy: nextPolicy as ClaudeNonMessagesPolicy,
                })
              }
            >
              <SelectTrigger className='w-full'>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {nonMessagesPolicyItems.map((item) => (
                    <SelectItem key={item.value} value={item.value}>
                      {item.label}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </Field>

          <Field
            orientation='horizontal'
            className='items-center justify-between rounded-lg border p-3'
          >
            <div className='flex flex-col gap-1'>
              <FieldLabel htmlFor='pool-claude-probe-redirect'>
                {t('Availability probe routing')}
              </FieldLabel>
              <FieldDescription>
                {t(
                  'Route tiny non-streaming probes (max_tokens ≤ 64, no tools, single short message) to Redirect-only or General accounts.'
                )}
              </FieldDescription>
            </div>
            <Switch
              id='pool-claude-probe-redirect'
              checked={value.probeRedirectEnabled}
              onCheckedChange={(checked) =>
                onChange({
                  ...value,
                  probeRedirectEnabled: checked,
                  probeFallbackToStrict: checked
                    ? value.probeFallbackToStrict
                    : false,
                })
              }
            />
          </Field>

          {value.probeRedirectEnabled && (
            <label className='flex cursor-pointer items-center gap-2.5 rounded-lg border border-dashed px-3 py-2 text-xs'>
              <Checkbox
                checked={value.probeFallbackToStrict}
                onCheckedChange={(checked) =>
                  onChange({
                    ...value,
                    probeFallbackToStrict: checked === true,
                  })
                }
              />
              <span className='text-muted-foreground'>
                {t(
                  'Allow probes to fall back to Official-clients-only accounts when no redirect/general account is available'
                )}
              </span>
            </label>
          )}

          <Field
            orientation='horizontal'
            className='items-center justify-between rounded-lg border p-3'
          >
            <div className='flex flex-col gap-1'>
              <FieldLabel htmlFor='pool-claude-session-metadata'>
                {t('Inject session metadata (metadata.user_id)')}
              </FieldLabel>
              <FieldDescription>
                {t(
                  'Derive a stable conversation metadata.user_id when missing so downstream routers preserve sticky sessions and prompt cache.'
                )}
              </FieldDescription>
            </div>
            <Switch
              id='pool-claude-session-metadata'
              checked={value.sessionMetadata}
              onCheckedChange={(checked) =>
                onChange({ ...value, sessionMetadata: checked })
              }
            />
          </Field>
        </FieldGroup>
      </FieldSet>

      <FieldSet>
        <FieldLegend>
          {t('Pool account classification')}
          {poolId ? ` (${members.length})` : ''}
        </FieldLegend>
        {!poolId ? (
          <FieldDescription>
            {t(
              'Save this pool and add member accounts to assign their routing roles here.'
            )}
          </FieldDescription>
        ) : membersQuery.isLoading ? (
          <div className='space-y-2'>
            <Skeleton className='h-11 w-full rounded-lg' />
            <Skeleton className='h-11 w-full rounded-lg' />
          </div>
        ) : members.length === 0 ? (
          <FieldDescription>
            {t(
              'No accounts in this pool yet. Add accounts from the Members action to classify them here.'
            )}
          </FieldDescription>
        ) : (
          <div className='space-y-2'>
            {members.map((member) => {
              const role =
                value.accountRoles[String(member.account_id)] ?? 'general'
              return (
                <div
                  key={member.account_id}
                  className='flex flex-col gap-2 rounded-lg border p-2.5 sm:flex-row sm:items-center sm:justify-between'
                >
                  <div className='min-w-0 flex-1'>
                    <div className='flex items-center gap-1.5'>
                      <span className='text-muted-foreground font-mono text-xs'>
                        #{member.account_id}
                      </span>
                      <span className='truncate text-sm font-medium'>
                        {member.name}
                      </span>
                    </div>
                    <div className='mt-1 flex items-center gap-1.5'>
                      <Badge variant='outline' className='h-5 text-[11px]'>
                        {t('Priority {{priority}}', {
                          priority: member.priority,
                        })}
                      </Badge>
                      <Badge
                        variant={
                          member.status === 'active' && member.schedulable
                            ? 'secondary'
                            : 'destructive'
                        }
                        className='h-5 text-[11px]'
                      >
                        {member.status === 'active' && member.schedulable
                          ? t('Active')
                          : t('Unavailable')}
                      </Badge>
                    </div>
                  </div>
                  <div className='w-full sm:w-52'>
                    <Select
                      items={accountRoleItems}
                      value={role}
                      onValueChange={(nextRole) =>
                        setAccountRole(
                          member.account_id,
                          nextRole as ClaudePoolAccountRole
                        )
                      }
                    >
                      <SelectTrigger className='w-full'>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          {accountRoleItems.map((item) => (
                            <SelectItem key={item.value} value={item.value}>
                              {item.label}
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </div>
                </div>
              )
            })}
            <FieldDescription className='pt-1 text-xs leading-relaxed'>
              {t(
                'Official clients only: exclusively handles whitelisted non-probe traffic. General: handles redirected/probe traffic and acts as fallback for official traffic. Redirect & probes only: exclusively handles redirected and probe traffic.'
              )}
            </FieldDescription>
          </div>
        )}
      </FieldSet>
    </>
  )
}

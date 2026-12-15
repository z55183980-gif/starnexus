/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { z } from 'zod'
import { CHANNEL_STATUS, MODEL_FETCHABLE_TYPES } from '../constants'
import type { Channel } from '../types'

const RESPONSES_WEBSOCKET_V2_CHANNEL_TYPES = new Set([1, 59])

// ============================================================================
// Form Validation Schema
// ============================================================================

export const ADVANCED_CUSTOM_DEFAULT_CONFIG = JSON.stringify(
  {
    advanced_routes: [
      {
        incoming_path: '/v1/alpha/search',
        upstream_path: '/v1/alpha/search',
        converter: 'none',
        models: [],
      },
    ],
  },
  null,
  2
)

const channelFormBaseSchema = z.object({
  name: z.string().min(1, 'Channel name is required'),
  type: z.number().min(0, 'Channel type is required'),
  base_url: z.string().optional(),
  key: z.string(),
  credential_source: z.enum(['channel_key', 'local_account_pool']),
  upstream_account_pool_id: z.number().nullable().optional(),
  openai_organization: z.string().optional(),
  models: z.string().min(1, 'At least one model is required'),
  group: z.array(z.string()).min(1, 'At least one group is required'),
  model_mapping: z.string().optional(),
  priority: z.number().optional(),
  weight: z.number().optional(),
  test_model: z.string().optional(),
  auto_ban: z.number().optional(),
  status: z.number(),
  status_code_mapping: z.string().optional(),
  tag: z.string().optional(),
  remark: z
    .string()
    .max(255, 'Remark must be less than 255 characters')
    .optional(),
  setting: z.string().optional(),
  param_override: z.string().optional(),
  header_override: z.string().optional(),
  settings: z.string().optional(),
  advanced_custom_config: z.string().optional(),
  other: z.string().optional(),
  // Multi-key options (not sent to backend directly)
  multi_key_mode: z.enum(['single', 'batch', 'multi_to_single']).optional(),
  multi_key_type: z.enum(['random', 'polling']).optional(),
  batch_add_set_key_prefix_2_name: z.boolean().optional(),
  key_mode: z.enum(['append', 'replace']).optional(), // For editing multi-key channels
  // Channel extra settings (stored in setting JSON, not sent directly)
  force_format: z.boolean().optional(),
  thinking_to_content: z.boolean().optional(),
  proxy: z.string().optional(),
  pass_through_body_enabled: z.boolean().optional(),
  system_prompt: z.string().optional(),
  system_prompt_override: z.boolean().optional(),
  zqbapi_material_mode: z
    .enum(['off', 'retry_only', 'face_preflight', 'always'])
    .optional(),
  zqbapi_group_id: z.string().optional(),
  zqbapi_project_name: z.string().optional(),
  zqbapi_asset_group_type: z.enum(['virtual', 'real']).optional(),
  zqbapi_auto_normalize: z.boolean().optional(),
  doubao_video2_material_mode: z
    .enum(['off', 'retry_only', 'face_preflight', 'always'])
    .optional(),
  doubao_video2_group_id: z.string().optional(),
  // Type-specific settings (stored in settings JSON)
  is_enterprise_account: z.boolean().optional(), // OpenRouter specific
  vertex_key_type: z.enum(['json', 'api_key']).optional(), // Vertex AI specific
  aws_key_type: z.enum(['ak_sk', 'api_key']).optional(), // AWS specific
  azure_responses_version: z.string().optional(), // Azure specific
  // Field passthrough controls (stored in settings JSON)
  allow_service_tier: z.boolean().optional(), // OpenAI/Anthropic
  disable_store: z.boolean().optional(), // OpenAI only
  responses_websocket_v2_enabled: z.boolean().optional(), // OpenAI/Sub2API Responses WSv2
  responses_websocket_v2_replay_enabled: z.boolean().optional(), // Explicit at-least-once retry opt-in
  alpha_search_enabled: z.boolean().optional(), // OpenAI-compatible Alpha Search endpoint
  allow_safety_identifier: z.boolean().optional(), // OpenAI only
  allow_include_obfuscation: z.boolean().optional(), // OpenAI: include usage obfuscation
  allow_inference_geo: z.boolean().optional(), // OpenAI/Anthropic: inference geography
  allow_speed: z.boolean().optional(), // Anthropic: speed mode control
  claude_responses_proxy_enabled: z.boolean().optional(),
  claude_beta_query: z.boolean().optional(), // Anthropic: beta query passthrough
  claude_session_metadata: z.boolean().optional(), // Anthropic: inject stable metadata.user_id
  claude_messages_only: z.boolean().optional(), // Anthropic: allow native /v1/messages only
  claude_client_limit_mode: z
    .enum(['off', 'header_only', 'header_and_body'])
    .optional(), // Anthropic: official Claude client whitelist mode
  claude_allowed_clients: z.array(z.string()).optional(), // Anthropic: allowed official Claude client types
  probe_redirect_channel_id: z.number().int().min(0).optional(), // Anthropic: unified redirect channel ID for probes & non-whitelisted clients (0 = off)
  // Upstream model update settings (stored in settings JSON)
  upstream_model_update_check_enabled: z.boolean().optional(),
  upstream_model_update_auto_sync_enabled: z.boolean().optional(),
  upstream_model_update_ignored_models: z.string().optional(),
})

export const channelFormSchema = channelFormBaseSchema.superRefine(
  (data, ctx) => {
    if (data.credential_source === 'local_account_pool') {
      if (data.type !== 1 && data.type !== 14) {
        ctx.addIssue({
          code: 'custom',
          path: ['credential_source'],
          message:
            'Local account pools use the OpenAI or Anthropic channel type',
        })
      }
      if (!data.upstream_account_pool_id) {
        ctx.addIssue({
          code: 'custom',
          path: ['upstream_account_pool_id'],
          message: 'Select a local account pool',
        })
      }
    }

    if (
      data.type === 62 &&
      (data.doubao_video2_material_mode ?? 'off') !== 'off' &&
      !data.doubao_video2_group_id?.trim()
    ) {
      ctx.addIssue({
        code: 'custom',
        path: ['doubao_video2_group_id'],
        message: 'Material Group ID is required when material mode is enabled',
      })
    }

    if (data.type !== 58) return

    try {
      const config = JSON.parse(data.advanced_custom_config || '')
      if (
        !config ||
        typeof config !== 'object' ||
        Array.isArray(config) ||
        !Array.isArray(config.advanced_routes) ||
        config.advanced_routes.length === 0
      ) {
        throw new Error('missing routes')
      }
    } catch {
      ctx.addIssue({
        code: 'custom',
        path: ['advanced_custom_config'],
        message: 'Advanced Custom requires valid route JSON',
      })
    }
  }
)

export type ChannelFormValues = z.infer<typeof channelFormSchema>
export type ChannelCreationMode = 'upstream' | 'local'
export type LocalAccountPoolChannelPreset = {
  id: number
  name: string
  platform: 'openai' | 'anthropic'
  description?: string
  account_count?: number
  active_count?: number
}

export const CLAUDE_CLIENT_LIMIT_MODES = [
  'off',
  'header_only',
  'header_and_body',
] as const

export type ClaudeClientLimitMode = (typeof CLAUDE_CLIENT_LIMIT_MODES)[number]

export const CLAUDE_ALLOWED_CLIENT_OPTIONS = [
  { value: 'cli', labelKey: 'Claude Code CLI' },
  { value: 'claude-desktop-3p', labelKey: 'Claude Desktop Code' },
  { value: 'local-agent', labelKey: 'Claude Desktop Local Agent' },
  { value: 'claude-desktop-electron', labelKey: 'Claude Desktop Electron probe' },
  { value: 'claude-vscode', labelKey: 'Claude VSCode' },
] as const

export const DEFAULT_CLAUDE_ALLOWED_CLIENTS: string[] = [
  'cli',
  'claude-desktop-3p',
  'local-agent',
  'claude-desktop-electron',
]

const VALID_CLAUDE_ALLOWED_CLIENT_SET = new Set<string>(
  CLAUDE_ALLOWED_CLIENT_OPTIONS.map((item) => item.value)
)

function normalizeClaudeClientLimitMode(value: unknown): ClaudeClientLimitMode {
  if (value === 'header_only' || value === 'header_and_body') return value
  return 'off'
}

function normalizeClaudeAllowedClients(value: unknown): string[] {
  if (!Array.isArray(value)) return []
  const seen = new Set<string>()
  const out: string[] = []
  for (const item of value) {
    const key = String(item || '').trim().toLowerCase()
    if (!VALID_CLAUDE_ALLOWED_CLIENT_SET.has(key) || seen.has(key)) continue
    seen.add(key)
    out.push(key)
  }
  return out
}

// ============================================================================
// Default Form Values
// ============================================================================

export const CHANNEL_FORM_DEFAULT_VALUES: ChannelFormValues = {
  name: '',
  type: 1,
  base_url: '',
  key: '',
  credential_source: 'channel_key',
  upstream_account_pool_id: null,
  openai_organization: '',
  models: '',
  group: ['default'],
  model_mapping: '',
  priority: 0,
  weight: 0,
  test_model: '',
  auto_ban: 1,
  status: CHANNEL_STATUS.ENABLED,
  status_code_mapping: '',
  tag: '',
  remark: '',
  setting: '',
  param_override: '',
  header_override: '',
  settings: '{}',
  advanced_custom_config: ADVANCED_CUSTOM_DEFAULT_CONFIG,
  other: '',
  multi_key_mode: 'single',
  multi_key_type: 'random',
  batch_add_set_key_prefix_2_name: false,
  key_mode: 'append',
  // Channel extra settings
  force_format: false,
  thinking_to_content: false,
  proxy: '',
  pass_through_body_enabled: false,
  system_prompt: '',
  system_prompt_override: false,
  // Type-specific settings
  is_enterprise_account: false,
  vertex_key_type: 'json',
  aws_key_type: 'ak_sk',
  azure_responses_version: '',
  // Field passthrough controls
  allow_service_tier: false,
  disable_store: false,
  responses_websocket_v2_enabled: false,
  responses_websocket_v2_replay_enabled: false,
  alpha_search_enabled: false,
  allow_safety_identifier: false,
  allow_include_obfuscation: false,
  allow_inference_geo: false,
  allow_speed: false,
  claude_responses_proxy_enabled: false,
  claude_beta_query: false,
  claude_session_metadata: false,
  claude_messages_only: false,
  claude_client_limit_mode: 'off',
  claude_allowed_clients: [...DEFAULT_CLAUDE_ALLOWED_CLIENTS],
  probe_redirect_channel_id: 0,
  upstream_model_update_check_enabled: false,
  upstream_model_update_auto_sync_enabled: false,
  upstream_model_update_ignored_models: '',
  zqbapi_material_mode: 'face_preflight',
  zqbapi_group_id: '',
  zqbapi_project_name: '',
  zqbapi_asset_group_type: 'virtual',
  zqbapi_auto_normalize: true,
  doubao_video2_material_mode: 'off',
  doubao_video2_group_id: '',
}

export function getChannelCreateDefaultValues(
  mode: ChannelCreationMode,
  accountPool?: LocalAccountPoolChannelPreset | null
): ChannelFormValues {
  if (mode === 'local') {
    return {
      ...CHANNEL_FORM_DEFAULT_VALUES,
      name: accountPool?.name ?? '',
      type: accountPool?.platform === 'anthropic' ? 14 : 1,
      credential_source: 'local_account_pool',
      upstream_account_pool_id: accountPool?.id ?? null,
      multi_key_mode: 'single',
      responses_websocket_v2_enabled: false,
      responses_websocket_v2_replay_enabled: false,
    }
  }

  return {
    ...CHANNEL_FORM_DEFAULT_VALUES,
    credential_source: 'channel_key',
    upstream_account_pool_id: null,
  }
}

export function requiresChannelKeyForCreate(
  formData: Pick<ChannelFormValues, 'credential_source'>
): boolean {
  return formData.credential_source !== 'local_account_pool'
}

// ============================================================================
// Transform Functions
// ============================================================================

/**
 * Transform Channel from API to Form default values
 */
export function transformChannelToFormDefaults(
  channel: Channel
): ChannelFormValues {
  const useAccountPool = channel.credential_source === 'local_account_pool'
  // Parse channel extra settings from setting field
  let extraSettings = {
    force_format: false,
    thinking_to_content: false,
    proxy: '',
    pass_through_body_enabled: false,
    system_prompt: '',
    system_prompt_override: false,
    zqbapi_material_mode: 'face_preflight' as const,
    zqbapi_group_id: '',
    zqbapi_project_name: '',
    zqbapi_asset_group_type: 'virtual' as const,
    zqbapi_auto_normalize: true,
    doubao_video2_material_mode: 'off' as const,
    doubao_video2_group_id: '',
  }

  if (channel.setting) {
    try {
      const parsed = JSON.parse(channel.setting)
      extraSettings = {
        force_format: parsed.force_format || false,
        thinking_to_content: parsed.thinking_to_content || false,
        proxy: useAccountPool ? '' : parsed.proxy || '',
        pass_through_body_enabled: useAccountPool
          ? false
          : parsed.pass_through_body_enabled || false,
        system_prompt: parsed.system_prompt || '',
        system_prompt_override: parsed.system_prompt_override || false,
        zqbapi_material_mode: parsed.zqbapi?.material_mode || 'face_preflight',
        zqbapi_group_id: parsed.zqbapi?.group_id || '',
        zqbapi_project_name: parsed.zqbapi?.project_name || '',
        zqbapi_asset_group_type: parsed.zqbapi?.asset_group_type || 'virtual',
        zqbapi_auto_normalize: parsed.zqbapi?.auto_normalize !== false,
        doubao_video2_material_mode:
          parsed.doubao_video2?.material_mode || 'off',
        doubao_video2_group_id: parsed.doubao_video2?.group_id || '',
      }
    } catch (error) {
      // eslint-disable-next-line no-console
      console.error('Failed to parse channel setting:', error)
    }
  }

  // Parse type-specific settings from settings field
  let vertexKeyType: 'json' | 'api_key' = 'json'
  let azureResponsesVersion = ''
  let isEnterpriseAccount = false
  let awsKeyType: 'ak_sk' | 'api_key' = 'ak_sk'
  let allowServiceTier = false
  let disableStore = false
  let responsesWebSocketV2Enabled = false
  let responsesWebSocketV2ReplayEnabled = false
  let alphaSearchEnabled = false
  let allowSafetyIdentifier = false
  let allowIncludeObfuscation = false
  let allowInferenceGeo = false
  let allowSpeed = false
  let claudeResponsesProxyEnabled = false
  let claudeBetaQuery = false
  let claudeSessionMetadata = false
  let claudeMessagesOnly = false
  let claudeClientLimitMode: ClaudeClientLimitMode = 'off'
  let claudeAllowedClients: string[] = [...DEFAULT_CLAUDE_ALLOWED_CLIENTS]
  let probeRedirectChannelId = 0
  let upstreamModelUpdateCheckEnabled = false
  let upstreamModelUpdateAutoSyncEnabled = false
  let upstreamModelUpdateIgnoredModels = ''
  let advancedCustomConfig = ADVANCED_CUSTOM_DEFAULT_CONFIG

  if (channel.settings) {
    try {
      const parsed = JSON.parse(channel.settings)
      vertexKeyType = parsed.vertex_key_type || 'json'
      azureResponsesVersion = parsed.azure_responses_version || ''
      isEnterpriseAccount = parsed.openrouter_enterprise === true
      awsKeyType = parsed.aws_key_type || 'ak_sk'
      allowServiceTier = parsed.allow_service_tier === true
      disableStore = parsed.disable_store === true
      responsesWebSocketV2Enabled =
        parsed.responses_websocket_v2_enabled === true
      responsesWebSocketV2ReplayEnabled =
        parsed.responses_websocket_v2_replay_enabled === true
      alphaSearchEnabled = parsed.alpha_search_enabled === true
      allowSafetyIdentifier = parsed.allow_safety_identifier === true
      allowIncludeObfuscation = parsed.allow_include_obfuscation === true
      allowInferenceGeo = parsed.allow_inference_geo === true
      allowSpeed = parsed.allow_speed === true
      claudeResponsesProxyEnabled =
        parsed.claude_responses_proxy_enabled === true
      claudeBetaQuery = parsed.claude_beta_query === true
      claudeSessionMetadata = parsed.claude_session_metadata === true
      claudeMessagesOnly = parsed.claude_messages_only === true
      claudeClientLimitMode = normalizeClaudeClientLimitMode(
        parsed.claude_client_limit_mode
      )
      const parsedAllowedClients = normalizeClaudeAllowedClients(
        parsed.claude_allowed_clients
      )
      claudeAllowedClients =
        parsedAllowedClients.length > 0
          ? parsedAllowedClients
          : [...DEFAULT_CLAUDE_ALLOWED_CLIENTS]
      probeRedirectChannelId =
        typeof parsed.probe_redirect_channel_id === 'number' &&
        parsed.probe_redirect_channel_id > 0
          ? parsed.probe_redirect_channel_id
          : 0
      upstreamModelUpdateCheckEnabled =
        parsed.upstream_model_update_check_enabled === true
      upstreamModelUpdateAutoSyncEnabled =
        parsed.upstream_model_update_auto_sync_enabled === true
      upstreamModelUpdateIgnoredModels = Array.isArray(
        parsed.upstream_model_update_ignored_models
      )
        ? parsed.upstream_model_update_ignored_models.join(',')
        : ''
      if (
        parsed.advanced_custom &&
        typeof parsed.advanced_custom === 'object' &&
        !Array.isArray(parsed.advanced_custom)
      ) {
        advancedCustomConfig = JSON.stringify(parsed.advanced_custom, null, 2)
      }
    } catch (error) {
      // eslint-disable-next-line no-console
      console.error('Failed to parse channel settings:', error)
    }
  }

  return {
    name: channel.name || '',
    type:
      channel.credential_source === 'local_account_pool'
        ? channel.type === 14
          ? 14
          : 1
        : channel.type,
    base_url: channel.base_url || '',
    key: '', // Never populate key from backend for security
    credential_source:
      channel.credential_source === 'local_account_pool'
        ? 'local_account_pool'
        : 'channel_key',
    upstream_account_pool_id: channel.upstream_account_pool_id ?? null,
    openai_organization: channel.openai_organization || '',
    models: channel.models || '',
    group: parseGroups(channel.group || 'default'),
    model_mapping: useAccountPool ? '' : channel.model_mapping || '',
    priority: channel.priority || 0,
    weight: channel.weight || 0,
    test_model: channel.test_model || '',
    auto_ban: channel.auto_ban ?? 1,
    status: channel.status,
    status_code_mapping: channel.status_code_mapping || '',
    tag: channel.tag || '',
    remark: channel.remark || '',
    setting: channel.setting || '',
    param_override: channel.param_override || '',
    header_override: useAccountPool ? '' : channel.header_override || '',
    settings: channel.settings || '{}',
    advanced_custom_config: advancedCustomConfig,
    other: channel.other || '',
    multi_key_mode: 'single',
    multi_key_type: channel.channel_info.multi_key_mode || 'random',
    batch_add_set_key_prefix_2_name: false,
    key_mode: 'append', // Default to append mode for editing multi-key channels
    // Channel extra settings
    ...extraSettings,
    // Type-specific settings
    is_enterprise_account: isEnterpriseAccount,
    vertex_key_type: vertexKeyType,
    azure_responses_version: azureResponsesVersion,
    aws_key_type: awsKeyType,
    allow_service_tier: allowServiceTier,
    disable_store: disableStore,
    responses_websocket_v2_enabled: responsesWebSocketV2Enabled,
    responses_websocket_v2_replay_enabled: responsesWebSocketV2ReplayEnabled,
    alpha_search_enabled: useAccountPool ? false : alphaSearchEnabled,
    allow_include_obfuscation: allowIncludeObfuscation,
    allow_inference_geo: allowInferenceGeo,
    allow_speed: allowSpeed,
    claude_responses_proxy_enabled: useAccountPool
      ? false
      : claudeResponsesProxyEnabled,
    claude_beta_query: claudeBetaQuery,
    claude_session_metadata: claudeSessionMetadata,
    claude_messages_only: claudeMessagesOnly,
    claude_client_limit_mode: claudeClientLimitMode,
    claude_allowed_clients: claudeAllowedClients,
    probe_redirect_channel_id: probeRedirectChannelId,
    allow_safety_identifier: allowSafetyIdentifier,
    upstream_model_update_check_enabled: upstreamModelUpdateCheckEnabled,
    upstream_model_update_auto_sync_enabled: upstreamModelUpdateAutoSyncEnabled,
    upstream_model_update_ignored_models: upstreamModelUpdateIgnoredModels,
  }
}

/**
 * Build the setting JSON string from form extra settings
 */
function buildSettingJSON(formData: ChannelFormValues): string {
  const useAccountPool = formData.credential_source === 'local_account_pool'
  const settingObj: Record<string, unknown> = {
    force_format: formData.force_format || false,
    thinking_to_content: formData.thinking_to_content || false,
    proxy: useAccountPool ? '' : formData.proxy || '',
    pass_through_body_enabled: useAccountPool
      ? false
      : formData.pass_through_body_enabled || false,
    system_prompt: formData.system_prompt || '',
    system_prompt_override: formData.system_prompt_override || false,
  }
  if (formData.type === 61) {
    settingObj.zqbapi = {
      material_mode: formData.zqbapi_material_mode || 'face_preflight',
      group_id: formData.zqbapi_group_id?.trim() || '',
      project_name: formData.zqbapi_project_name?.trim() || '',
      asset_group_type: formData.zqbapi_asset_group_type || 'virtual',
      auto_normalize: formData.zqbapi_auto_normalize !== false,
    }
  }
  if (formData.type === 62) {
    settingObj.doubao_video2 = {
      material_mode: formData.doubao_video2_material_mode || 'off',
      group_id: formData.doubao_video2_group_id?.trim() || '',
    }
  }
  return JSON.stringify(settingObj)
}

/**
 * Build the settings JSON string (for type-specific config like vertex_key_type)
 */
function buildSettingsJSON(formData: ChannelFormValues): string {
  const useAccountPool = formData.credential_source === 'local_account_pool'
  let settingsObj: Record<string, unknown> = {}

  // Try to parse existing settings first
  if (formData.settings && formData.settings !== '{}') {
    try {
      settingsObj = JSON.parse(formData.settings)
    } catch (error) {
      // eslint-disable-next-line no-console
      console.error('Failed to parse existing settings:', error)
    }
  }

  // Add vertex_key_type for Vertex AI channels (type 41)
  if (formData.type === 41) {
    settingsObj.vertex_key_type = formData.vertex_key_type || 'json'
  } else if ('vertex_key_type' in settingsObj) {
    delete settingsObj.vertex_key_type
  }

  // Add azure_responses_version for Azure channels (type 3)
  if (formData.type === 3 && formData.azure_responses_version) {
    settingsObj.azure_responses_version = formData.azure_responses_version
  } else if ('azure_responses_version' in settingsObj) {
    delete settingsObj.azure_responses_version
  }

  // Add enterprise account setting for OpenRouter (type 20)
  if (formData.type === 20) {
    settingsObj.openrouter_enterprise = formData.is_enterprise_account === true
  } else if ('openrouter_enterprise' in settingsObj) {
    delete settingsObj.openrouter_enterprise
  }

  // Add aws_key_type for AWS channels (type 33)
  if (formData.type === 33) {
    settingsObj.aws_key_type = formData.aws_key_type || 'ak_sk'
  } else if ('aws_key_type' in settingsObj) {
    delete settingsObj.aws_key_type
  }

  if (formData.type === 58) {
    settingsObj.advanced_custom = JSON.parse(
      formData.advanced_custom_config || ADVANCED_CUSTOM_DEFAULT_CONFIG
    )
  } else if ('advanced_custom' in settingsObj) {
    delete settingsObj.advanced_custom
  }

  // Field passthrough controls:
  // - OpenAI (type 1) and Anthropic (type 14): allow_service_tier
  // - OpenAI only: Alpha Search capability and request field controls
  if (formData.type === 1 || formData.type === 14) {
    settingsObj.allow_service_tier = formData.allow_service_tier === true
  } else if ('allow_service_tier' in settingsObj) {
    delete settingsObj.allow_service_tier
  }

  if (RESPONSES_WEBSOCKET_V2_CHANNEL_TYPES.has(formData.type)) {
    settingsObj.responses_websocket_v2_enabled =
      formData.credential_source !== 'local_account_pool' &&
      formData.responses_websocket_v2_enabled === true
    settingsObj.responses_websocket_v2_replay_enabled =
      settingsObj.responses_websocket_v2_enabled === true &&
      formData.responses_websocket_v2_replay_enabled === true
  } else {
    delete settingsObj.responses_websocket_v2_enabled
    delete settingsObj.responses_websocket_v2_replay_enabled
  }

  if (formData.type === 1) {
    if (useAccountPool) delete settingsObj.alpha_search_enabled
    else
      settingsObj.alpha_search_enabled = formData.alpha_search_enabled === true
    settingsObj.disable_store = formData.disable_store === true
    settingsObj.allow_safety_identifier =
      formData.allow_safety_identifier === true
    settingsObj.allow_include_obfuscation =
      formData.allow_include_obfuscation === true
    settingsObj.allow_inference_geo = formData.allow_inference_geo === true
  } else {
    if ('alpha_search_enabled' in settingsObj)
      delete settingsObj.alpha_search_enabled
    if ('disable_store' in settingsObj) delete settingsObj.disable_store
    if ('allow_safety_identifier' in settingsObj)
      delete settingsObj.allow_safety_identifier
    if ('allow_include_obfuscation' in settingsObj)
      delete settingsObj.allow_include_obfuscation
    if (formData.type !== 14 && 'allow_inference_geo' in settingsObj)
      delete settingsObj.allow_inference_geo
  }

  // Anthropic (type 14): claude_beta_query, claude_session_metadata, claude_messages_only, claude_client_limit_mode, claude_allowed_clients, probe_redirect_channel_id, allow_inference_geo, allow_speed
  if (formData.type === 14) {
    settingsObj.allow_inference_geo = formData.allow_inference_geo === true
    settingsObj.allow_speed = formData.allow_speed === true
    settingsObj.claude_responses_proxy_enabled =
      !useAccountPool && formData.claude_responses_proxy_enabled === true
    settingsObj.claude_beta_query = formData.claude_beta_query === true
    settingsObj.claude_session_metadata =
      formData.claude_session_metadata === true
    settingsObj.claude_messages_only = formData.claude_messages_only === true
    const clientLimitMode = normalizeClaudeClientLimitMode(
      formData.claude_client_limit_mode
    )
    if (clientLimitMode !== 'off') {
      settingsObj.claude_client_limit_mode = clientLimitMode
      const allowedClients = normalizeClaudeAllowedClients(
        formData.claude_allowed_clients
      )
      settingsObj.claude_allowed_clients =
        allowedClients.length > 0
          ? allowedClients
          : [...DEFAULT_CLAUDE_ALLOWED_CLIENTS]
    } else {
      delete settingsObj.claude_client_limit_mode
      delete settingsObj.claude_allowed_clients
    }
    const probeRedirectChannelId = Math.trunc(
      Number(formData.probe_redirect_channel_id) || 0
    )
    if (probeRedirectChannelId > 0) {
      settingsObj.probe_redirect_channel_id = probeRedirectChannelId
    } else {
      delete settingsObj.probe_redirect_channel_id
    }
  } else {
    if ('allow_speed' in settingsObj) delete settingsObj.allow_speed
    delete settingsObj.claude_responses_proxy_enabled
    if ('claude_beta_query' in settingsObj) delete settingsObj.claude_beta_query
    if ('claude_session_metadata' in settingsObj)
      delete settingsObj.claude_session_metadata
    if ('claude_messages_only' in settingsObj)
      delete settingsObj.claude_messages_only
    if ('claude_client_limit_mode' in settingsObj)
      delete settingsObj.claude_client_limit_mode
    if ('claude_allowed_clients' in settingsObj)
      delete settingsObj.claude_allowed_clients
    if ('probe_redirect_channel_id' in settingsObj)
      delete settingsObj.probe_redirect_channel_id
  }

  // Upstream model update settings (for model-fetchable channel types)
  if (MODEL_FETCHABLE_TYPES.has(formData.type) && !useAccountPool) {
    settingsObj.upstream_model_update_check_enabled =
      formData.upstream_model_update_check_enabled === true
    settingsObj.upstream_model_update_auto_sync_enabled =
      settingsObj.upstream_model_update_check_enabled === true &&
      formData.upstream_model_update_auto_sync_enabled === true
    settingsObj.upstream_model_update_ignored_models = Array.from(
      new Set(
        String(formData.upstream_model_update_ignored_models || '')
          .split(',')
          .map((model) => model.trim())
          .filter(Boolean)
      )
    )
    if (
      !Array.isArray(settingsObj.upstream_model_update_last_detected_models) ||
      settingsObj.upstream_model_update_check_enabled !== true
    ) {
      settingsObj.upstream_model_update_last_detected_models = []
    }
    if (typeof settingsObj.upstream_model_update_last_check_time !== 'number') {
      settingsObj.upstream_model_update_last_check_time = 0
    }
  } else {
    delete settingsObj.upstream_model_update_check_enabled
    delete settingsObj.upstream_model_update_auto_sync_enabled
    delete settingsObj.upstream_model_update_ignored_models
    delete settingsObj.upstream_model_update_last_detected_models
    delete settingsObj.upstream_model_update_last_removed_models
    delete settingsObj.upstream_model_update_last_check_time
  }

  return JSON.stringify(settingsObj)
}

/**
 * Transform form data to API payload for creating channel
 */
export function transformFormDataToCreatePayload(formData: ChannelFormValues): {
  mode: 'single' | 'batch' | 'multi_to_single'
  multi_key_mode?: 'random' | 'polling'
  batch_add_set_key_prefix_2_name?: boolean
  channel: Partial<Channel>
} {
  const useAccountPool = formData.credential_source === 'local_account_pool'
  const mode = useAccountPool ? 'single' : formData.multi_key_mode || 'single'

  const channel: Partial<Channel> = {
    name: formData.name,
    type: useAccountPool ? (formData.type === 14 ? 14 : 1) : formData.type,
    base_url: useAccountPool ? null : formData.base_url || null,
    key: useAccountPool ? '' : formData.key,
    credential_source: useAccountPool ? 'local_account_pool' : 'channel_key',
    upstream_account_pool_id: useAccountPool
      ? formData.upstream_account_pool_id
      : null,
    openai_organization: useAccountPool
      ? null
      : formData.openai_organization || null,
    models: formData.models,
    group: formatGroups(formData.group),
    model_mapping: useAccountPool ? null : formData.model_mapping || null,
    priority: formData.priority || null,
    weight: formData.weight || null,
    test_model: formData.test_model || null,
    auto_ban: formData.auto_ban ?? 1,
    status: formData.status,
    status_code_mapping: formData.status_code_mapping || null,
    tag: formData.tag || null,
    remark: formData.remark || '',
    setting: buildSettingJSON(formData),
    param_override: formData.param_override || null,
    header_override: useAccountPool ? null : formData.header_override || null,
    settings: buildSettingsJSON(formData),
    other: formData.other || '',
  }

  // Clean up empty strings to null for optional fields
  Object.keys(channel).forEach((key) => {
    if (channel[key as keyof typeof channel] === '') {
      ;(channel as Record<string, unknown>)[key] = null
    }
  })

  return {
    mode,
    multi_key_mode:
      mode === 'multi_to_single' ? formData.multi_key_type : undefined,
    batch_add_set_key_prefix_2_name:
      mode === 'batch' ? formData.batch_add_set_key_prefix_2_name : undefined,
    channel,
  }
}

/**
 * Transform form data to API payload for updating channel
 */
export function transformFormDataToUpdatePayload(
  formData: ChannelFormValues,
  channelId: number
): Partial<Channel> {
  const useAccountPool = formData.credential_source === 'local_account_pool'
  const payload: Partial<Channel> = {
    id: channelId,
    name: formData.name,
    type: useAccountPool ? (formData.type === 14 ? 14 : 1) : formData.type,
    credential_source: formData.credential_source,
    upstream_account_pool_id:
      formData.credential_source === 'local_account_pool'
        ? formData.upstream_account_pool_id
        : null,
    base_url: useAccountPool ? null : formData.base_url || null,
    openai_organization: useAccountPool
      ? null
      : formData.openai_organization || null,
    models: formData.models,
    group: formatGroups(formData.group),
    model_mapping: useAccountPool ? null : formData.model_mapping || null,
    priority: formData.priority ?? 0,
    weight: formData.weight ?? 0,
    test_model: formData.test_model || null,
    auto_ban: formData.auto_ban ?? 1,
    status: formData.status,
    status_code_mapping: formData.status_code_mapping || null,
    tag: formData.tag || null,
    remark: formData.remark || '',
    setting: buildSettingJSON(formData),
    param_override: formData.param_override || null,
    header_override: useAccountPool ? null : formData.header_override || null,
    settings: buildSettingsJSON(formData),
    other: formData.other || '',
  }

  // Only include key if it was changed (not empty)
  if (
    formData.credential_source !== 'local_account_pool' &&
    formData.key &&
    formData.key.trim()
  ) {
    payload.key = formData.key
  }

  // Clean up empty strings to null for optional fields
  Object.keys(payload).forEach((key) => {
    if (payload[key as keyof typeof payload] === '') {
      ;(payload as Record<string, unknown>)[key] = null
    }
  })

  // Send explicit empty strings for nullable fields so GORM updates can clear them.
  payload.base_url = useAccountPool ? '' : formData.base_url || ''
  payload.openai_organization = useAccountPool
    ? ''
    : formData.openai_organization || ''
  payload.test_model = formData.test_model || ''
  payload.tag = formData.tag || ''
  payload.remark = formData.remark || ''
  payload.model_mapping = useAccountPool ? '' : formData.model_mapping || ''
  payload.status_code_mapping = formData.status_code_mapping || ''
  payload.param_override = formData.param_override || ''
  payload.header_override = useAccountPool ? '' : formData.header_override || ''

  return payload
}

// ============================================================================
// Validation Helpers
// ============================================================================

/**
 * Validate JSON string
 */
export function validateJSON(value: string): boolean {
  if (!value || value.trim() === '') return true
  try {
    JSON.parse(value)
    return true
  } catch {
    return false
  }
}

/**
 * Validate model mapping format
 */
export function validateModelMapping(value: string): boolean {
  if (!value || value.trim() === '') return true
  return validateJSON(value)
}

/**
 * Parse models string to array
 */
export function parseModels(models: string): string[] {
  if (!models) return []
  return models
    .split(',')
    .map((m) => m.trim())
    .filter((m) => m.length > 0)
}

/**
 * Parse groups string to array
 */
export function parseGroups(groups: string): string[] {
  if (!groups) return []
  return groups
    .split(',')
    .map((g) => g.trim())
    .filter((g) => g.length > 0)
}

/**
 * Format models array to string
 */
export function formatModels(models: string[]): string {
  return models.join(',')
}

/**
 * Format groups array to string
 */
export function formatGroups(groups: string[]): string {
  return groups.join(',')
}

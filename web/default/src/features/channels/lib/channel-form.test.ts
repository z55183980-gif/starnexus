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
import assert from 'node:assert/strict'
import { describe, test } from 'node:test'
import {
  CHANNEL_FORM_DEFAULT_VALUES,
  channelFormSchema,
  getChannelCreateDefaultValues,
  requiresChannelKeyForCreate,
  transformFormDataToCreatePayload,
  transformFormDataToUpdatePayload,
  transformChannelToFormDefaults,
} from './channel-form'

describe('Claude Responses gateway capability', () => {
  test('defaults off and round-trips the explicit gateway opt-in', () => {
    assert.equal(
      CHANNEL_FORM_DEFAULT_VALUES.claude_responses_proxy_enabled,
      false
    )
    const payload = transformFormDataToUpdatePayload(
      {
        ...CHANNEL_FORM_DEFAULT_VALUES,
        name: 'Sub2API',
        type: 14,
        models: 'claude-opus-5-5',
        group: ['default'],
        claude_responses_proxy_enabled: true,
      },
      86
    )
    assert.equal(
      JSON.parse(payload.settings || '{}').claude_responses_proxy_enabled,
      true
    )
    const defaults = transformChannelToFormDefaults({
      ...payload,
      channel_info: {},
    } as Parameters<typeof transformChannelToFormDefaults>[0])
    assert.equal(defaults.claude_responses_proxy_enabled, true)
  })

  test('removes the capability when switching channel types', () => {
    const payload = transformFormDataToUpdatePayload(
      {
        ...CHANNEL_FORM_DEFAULT_VALUES,
        name: 'OpenAI',
        type: 1,
        models: 'gpt-5',
        group: ['default'],
        settings: JSON.stringify({ claude_responses_proxy_enabled: true }),
        claude_responses_proxy_enabled: true,
      },
      86
    )
    assert.equal(
      JSON.parse(payload.settings || '{}').claude_responses_proxy_enabled,
      undefined
    )
  })
})

describe('Claude native /v1/messages only setting', () => {
  test('defaults off and round-trips on Anthropic channels', () => {
    assert.equal(CHANNEL_FORM_DEFAULT_VALUES.claude_messages_only, false)
    const payload = transformFormDataToUpdatePayload(
      {
        ...CHANNEL_FORM_DEFAULT_VALUES,
        name: 'Claude测试-V3.0',
        type: 14,
        models: 'claude-sonnet-5-5',
        group: ['满血CLAUDE'],
        claude_messages_only: true,
      },
      92
    )
    assert.equal(
      JSON.parse(payload.settings || '{}').claude_messages_only,
      true
    )
    const defaults = transformChannelToFormDefaults({
      ...payload,
      channel_info: {},
    } as Parameters<typeof transformChannelToFormDefaults>[0])
    assert.equal(defaults.claude_messages_only, true)
  })

  test('removes claude_messages_only when switching away from Anthropic', () => {
    const payload = transformFormDataToUpdatePayload(
      {
        ...CHANNEL_FORM_DEFAULT_VALUES,
        name: 'OpenAI',
        type: 1,
        models: 'gpt-5',
        group: ['default'],
        settings: JSON.stringify({ claude_messages_only: true }),
        claude_messages_only: true,
      },
      92
    )
    assert.equal(
      JSON.parse(payload.settings || '{}').claude_messages_only,
      undefined
    )
  })
})

describe('Probe redirect channel setting', () => {
  test('defaults off and round-trips on Anthropic channels', () => {
    assert.equal(CHANNEL_FORM_DEFAULT_VALUES.probe_redirect_channel_id, 0)
    const payload = transformFormDataToUpdatePayload(
      {
        ...CHANNEL_FORM_DEFAULT_VALUES,
        name: 'Claude测试-V3.0',
        type: 14,
        models: 'claude-sonnet-5-5',
        group: ['满血CLAUDE'],
        probe_redirect_channel_id: 301,
      },
      92
    )
    assert.equal(
      JSON.parse(payload.settings || '{}').probe_redirect_channel_id,
      301
    )
    const defaults = transformChannelToFormDefaults({
      ...payload,
      channel_info: {},
    } as Parameters<typeof transformChannelToFormDefaults>[0])
    assert.equal(defaults.probe_redirect_channel_id, 301)
  })

  test('clearing the field removes the stored setting', () => {
    const payload = transformFormDataToUpdatePayload(
      {
        ...CHANNEL_FORM_DEFAULT_VALUES,
        name: 'Claude测试-V3.0',
        type: 14,
        models: 'claude-sonnet-5-5',
        group: ['满血CLAUDE'],
        settings: JSON.stringify({ probe_redirect_channel_id: 301 }),
        probe_redirect_channel_id: 0,
      },
      92
    )
    assert.equal(
      JSON.parse(payload.settings || '{}').probe_redirect_channel_id,
      undefined
    )
  })

  test('removes probe_redirect_channel_id when switching away from Anthropic', () => {
    const payload = transformFormDataToUpdatePayload(
      {
        ...CHANNEL_FORM_DEFAULT_VALUES,
        name: 'OpenAI',
        type: 1,
        models: 'gpt-5',
        group: ['default'],
        settings: JSON.stringify({ probe_redirect_channel_id: 301 }),
        probe_redirect_channel_id: 301,
      },
      92
    )
    assert.equal(
      JSON.parse(payload.settings || '{}').probe_redirect_channel_id,
      undefined
    )
  })

  test('round-trips and strips Claude client whitelist settings by channel type', () => {
    const defaults = transformChannelToFormDefaults({
      id: 92,
      name: 'Claude测试-V3.0',
      type: 14,
      key: '',
      credential_source: 'channel_key',
      status: 1,
      created_time: 0,
      test_time: 0,
      response_time: 0,
      balance: 0,
      balance_updated_time: 0,
      models: 'claude-opus-5-5',
      group: '满血CLAUDE优惠',
      used_quota: 0,
      other: '',
      other_info: '',
      remark: '',
      max_input_tokens: 0,
      channel_info: {
        is_multi_key: false,
        multi_key_size: 0,
        multi_key_polling_index: 0,
        multi_key_mode: 'random',
      },
      settings: JSON.stringify({
        claude_client_limit_mode: 'header_only',
        claude_allowed_clients: ['cli', 'claude-desktop-3p'],
        probe_redirect_channel_id: 15,
      }),
    })
    assert.equal(defaults.claude_client_limit_mode, 'header_only')
    assert.deepEqual(defaults.claude_allowed_clients, [
      'cli',
      'claude-desktop-3p',
    ])
    assert.equal(defaults.probe_redirect_channel_id, 15)

    const updated = transformFormDataToUpdatePayload(
      {
        ...defaults,
        claude_client_limit_mode: 'header_and_body',
        claude_allowed_clients: ['cli', 'local-agent'],
      },
      92
    )
    const parsed = JSON.parse(updated.settings || '{}')
    assert.equal(parsed.claude_client_limit_mode, 'header_and_body')
    assert.deepEqual(parsed.claude_allowed_clients, ['cli', 'local-agent'])
    assert.equal(parsed.probe_redirect_channel_id, 15)

    const stripped = transformFormDataToUpdatePayload(
      {
        ...defaults,
        type: 1,
        claude_client_limit_mode: 'header_only',
      },
      92
    )
    const strippedSettings = JSON.parse(stripped.settings || '{}')
    assert.equal('claude_client_limit_mode' in strippedSettings, false)
    assert.equal('claude_allowed_clients' in strippedSettings, false)
  })
})

describe('DoubaoVideo2.0 material settings', () => {
  test('keeps material automation disabled by default', () => {
    const payload = transformFormDataToCreatePayload({
      ...CHANNEL_FORM_DEFAULT_VALUES,
      name: 'doubao video 2',
      type: 62,
      key: 'kz-test',
      models: 'dreamina-seedance-2-0-260128',
      group: ['default'],
    })
    const setting = JSON.parse(payload.channel.setting || '{}')

    assert.equal(setting.doubao_video2.material_mode, 'off')
    assert.equal(setting.doubao_video2.group_id, '')
  })

  test('requires a group and serializes enabled settings independently', () => {
    const invalid = channelFormSchema.safeParse({
      ...CHANNEL_FORM_DEFAULT_VALUES,
      name: 'doubao video 2',
      type: 62,
      key: 'kz-test',
      models: 'dreamina-seedance-2-0-260128',
      group: ['default'],
      doubao_video2_material_mode: 'always',
    })
    assert.equal(invalid.success, false)

    const payload = transformFormDataToCreatePayload({
      ...CHANNEL_FORM_DEFAULT_VALUES,
      name: 'doubao video 2',
      type: 62,
      key: 'kz-test',
      models: 'dreamina-seedance-2-0-260128',
      group: ['default'],
      doubao_video2_material_mode: 'face_preflight',
      doubao_video2_group_id: ' 191014526315921433 ',
    })
    const setting = JSON.parse(payload.channel.setting || '{}')
    assert.deepEqual(setting.doubao_video2, {
      material_mode: 'face_preflight',
      group_id: '191014526315921433',
    })
    assert.equal('zqbapi' in setting, false)
  })
})

function buildSettings(
  type: number,
  enabled: boolean,
  settings = '{}',
  replayEnabled = false
) {
  const payload = transformFormDataToUpdatePayload(
    {
      ...CHANNEL_FORM_DEFAULT_VALUES,
      name: 'test channel',
      type,
      models: 'gpt-5.6-sol',
      group: ['test3'],
      settings,
      responses_websocket_v2_enabled: enabled,
      responses_websocket_v2_replay_enabled: replayEnabled,
    },
    44
  )

  return JSON.parse(payload.settings || '{}') as Record<string, unknown>
}

describe('Responses WebSocket v2 channel settings', () => {
  test('persists the enabled flag for Sub2API channels', () => {
    const settings = buildSettings(59, true)

    assert.equal(settings.responses_websocket_v2_enabled, true)
  })

  test('persists the disabled flag for Sub2API channels', () => {
    const settings = buildSettings(59, false)

    assert.equal(settings.responses_websocket_v2_enabled, false)
  })

  test('persists replay only when Responses WebSocket v2 is enabled', () => {
    const enabled = buildSettings(59, true, '{}', true)
    const disabled = buildSettings(59, false, '{}', true)

    assert.equal(enabled.responses_websocket_v2_replay_enabled, true)
    assert.equal(disabled.responses_websocket_v2_replay_enabled, false)
  })

  test('removes the flag from unsupported channel types', () => {
    const settings = buildSettings(
      14,
      true,
      JSON.stringify({ responses_websocket_v2_enabled: true })
    )

    assert.equal('responses_websocket_v2_enabled' in settings, false)
    assert.equal('responses_websocket_v2_replay_enabled' in settings, false)
  })

  test('forces upstream websocket off for local account pools', () => {
    const payload = transformFormDataToUpdatePayload(
      {
        ...CHANNEL_FORM_DEFAULT_VALUES,
        name: 'local pool channel',
        type: 1,
        models: 'gpt-5.6-sol',
        group: ['test3'],
        credential_source: 'local_account_pool',
        upstream_account_pool_id: 9,
        responses_websocket_v2_enabled: true,
        responses_websocket_v2_replay_enabled: true,
      },
      44
    )
    const settings = JSON.parse(payload.settings || '{}') as Record<
      string,
      unknown
    >

    assert.equal(settings.responses_websocket_v2_enabled, false)
    assert.equal(settings.responses_websocket_v2_replay_enabled, false)
    assert.equal(payload.credential_source, 'local_account_pool')
    assert.equal(payload.upstream_account_pool_id, 9)
  })
})

describe('Channel creation modes', () => {
  test('uses channel credentials for upstream channels', () => {
    const defaults = getChannelCreateDefaultValues('upstream')

    assert.equal(defaults.credential_source, 'channel_key')
    assert.equal(defaults.upstream_account_pool_id, null)
    assert.equal(requiresChannelKeyForCreate(defaults), true)
  })

  test('uses a local account pool without requiring an API key', () => {
    const defaults = getChannelCreateDefaultValues('local')
    const payload = transformFormDataToCreatePayload({
      ...defaults,
      name: 'local openai pool',
      upstream_account_pool_id: 9,
      models: 'gpt-5.6-sol',
      group: ['test3'],
    })

    assert.equal(defaults.type, 1)
    assert.equal(defaults.credential_source, 'local_account_pool')
    assert.equal(requiresChannelKeyForCreate(defaults), false)
    assert.equal(payload.mode, 'single')
    assert.equal(payload.channel.key, null)
    assert.equal(payload.channel.credential_source, 'local_account_pool')
    assert.equal(payload.channel.upstream_account_pool_id, 9)
  })

  test('keeps account-owned protocol settings out of local channels', () => {
    const payload = transformFormDataToCreatePayload({
      ...CHANNEL_FORM_DEFAULT_VALUES,
      name: 'local openai pool',
      type: 1,
      credential_source: 'local_account_pool',
      upstream_account_pool_id: 9,
      models: 'public-model',
      group: ['test3'],
      key: 'legacy-key',
      base_url: 'https://legacy.example.com',
      openai_organization: 'legacy-org',
      model_mapping: '{"public-model":"upstream-model"}',
      header_override: '{"x-legacy":"value"}',
      proxy: 'socks5://127.0.0.1:1080',
      pass_through_body_enabled: true,
      alpha_search_enabled: true,
      settings: JSON.stringify({
        alpha_search_enabled: true,
        upstream_model_update_check_enabled: true,
        upstream_model_update_auto_sync_enabled: true,
      }),
      system_prompt: 'keep-channel-policy',
      allow_service_tier: true,
    })
    const setting = JSON.parse(payload.channel.setting || '{}') as Record<
      string,
      unknown
    >
    const settings = JSON.parse(payload.channel.settings || '{}') as Record<
      string,
      unknown
    >

    assert.equal(payload.channel.key, null)
    assert.equal(payload.channel.base_url, null)
    assert.equal(payload.channel.openai_organization, null)
    assert.equal(payload.channel.model_mapping, null)
    assert.equal(payload.channel.header_override, null)
    assert.equal(setting.proxy, '')
    assert.equal(setting.pass_through_body_enabled, false)
    assert.equal(setting.system_prompt, 'keep-channel-policy')
    assert.equal(settings.allow_service_tier, true)
    assert.equal('alpha_search_enabled' in settings, false)
    assert.equal('upstream_model_update_check_enabled' in settings, false)
    assert.equal('upstream_model_update_auto_sync_enabled' in settings, false)
  })

  test('prefills a published local channel from its account pool', () => {
    const defaults = getChannelCreateDefaultValues('local', {
      id: 10,
      name: 'Claude primary pool',
      platform: 'anthropic',
    })

    assert.equal(defaults.name, 'Claude primary pool')
    assert.equal(defaults.type, 14)
    assert.equal(defaults.credential_source, 'local_account_pool')
    assert.equal(defaults.upstream_account_pool_id, 10)
  })

  test('normalizes an edited legacy local Codex channel to OpenAI', () => {
    const payload = transformFormDataToUpdatePayload(
      {
        ...CHANNEL_FORM_DEFAULT_VALUES,
        name: 'legacy local pool',
        type: 57,
        credential_source: 'local_account_pool',
        upstream_account_pool_id: 9,
        models: 'gpt-5.6-sol',
        group: ['test3'],
      },
      44
    )

    assert.equal(payload.type, 1)
  })

  test('keeps Anthropic type for local Anthropic account pools', () => {
    const payload = transformFormDataToCreatePayload({
      ...CHANNEL_FORM_DEFAULT_VALUES,
      name: 'local anthropic pool',
      type: 14,
      credential_source: 'local_account_pool',
      upstream_account_pool_id: 10,
      models: 'claude-sonnet-4-5',
      group: ['test3'],
    })

    assert.equal(payload.channel.type, 14)
    assert.equal(payload.channel.credential_source, 'local_account_pool')
  })
})

describe('Alpha Search channel capability', () => {
  test('persists the capability for OpenAI channels', () => {
    const payload = transformFormDataToUpdatePayload(
      {
        ...CHANNEL_FORM_DEFAULT_VALUES,
        name: 'test channel',
        type: 1,
        models: 'gpt-5.6-sol',
        group: ['test3'],
        alpha_search_enabled: true,
      },
      44
    )
    const settings = JSON.parse(payload.settings || '{}') as Record<
      string,
      unknown
    >

    assert.equal(settings.alpha_search_enabled, true)
  })

  test('removes the capability from non-OpenAI channels', () => {
    const payload = transformFormDataToUpdatePayload(
      {
        ...CHANNEL_FORM_DEFAULT_VALUES,
        name: 'test channel',
        type: 14,
        models: 'gpt-5.6-sol',
        group: ['test3'],
        settings: JSON.stringify({ alpha_search_enabled: true }),
        alpha_search_enabled: true,
      },
      44
    )
    const settings = JSON.parse(payload.settings || '{}') as Record<
      string,
      unknown
    >

    assert.equal('alpha_search_enabled' in settings, false)
  })
})

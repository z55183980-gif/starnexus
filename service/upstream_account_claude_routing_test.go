package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/require"
)

func createClaudeRouterTestAccount(t *testing.T, name string, poolID int, priority int) model.UpstreamAccount {
	t.Helper()
	input := UpstreamAccountCreateInput{
		Account: model.UpstreamAccount{
			Name:        name,
			Platform:    constant.UpstreamPlatformAnthropic,
			Type:        constant.UpstreamAccountTypeAPIKey,
			Extra:       `{"anthropic_passthrough":true}`,
			Concurrency: 5,
			Priority:    priority,
			Weight:      1,
			Status:      constant.UpstreamStatusActive,
			Schedulable: true,
		},
		Credentials: map[string]any{
			"api_key":               "sk-test-" + name,
			"base_url":              "https://example.com",
			"anthropic_passthrough": true,
		},
		PoolIds: []int{poolID},
	}
	require.NoError(t, CreateUpstreamAccount(&input))
	return input.Account
}

func TestParseUpstreamAccountSchedulerConfigClaudeTrafficRouting(t *testing.T) {
	cfg, err := model.ParseUpstreamAccountSchedulerConfig(`{
		"version": 1,
		"claude_traffic_routing": {
			"client_limit_mode": "header_only",
			"allowed_clients": ["cli", "claude-vscode"],
			"non_messages_policy": "redirect",
			"probe_redirect_enabled": true,
			"probe_fallback_to_strict": false,
			"session_metadata": true,
			"account_roles": {"711": "strict", "712": "general", "713": "redirect_only"}
		}
	}`)
	require.NoError(t, err)
	require.NotNil(t, cfg.ClaudeTrafficRouting)
	require.True(t, cfg.ClaudeTrafficRouting.IsActive())
	require.Equal(t, dto.ClaudeClientLimitModeHeaderOnly, cfg.ClaudeTrafficRouting.EffectiveClientLimitMode())
	require.Equal(t, []string{dto.ClaudeClientCLI, dto.ClaudeClientVSCode}, cfg.ClaudeTrafficRouting.EffectiveAllowedClients())
	require.Equal(t, model.ClaudeNonMessagesPolicyRedirect, cfg.ClaudeTrafficRouting.EffectiveNonMessagesPolicy())
	require.Equal(t, model.UpstreamAccountRoleStrict, cfg.ClaudeTrafficRouting.AccountRole(711))
	require.Equal(t, model.UpstreamAccountRoleGeneral, cfg.ClaudeTrafficRouting.AccountRole(712))
	require.Equal(t, model.UpstreamAccountRoleRedirectOnly, cfg.ClaudeTrafficRouting.AccountRole(713))
	require.Equal(t, model.UpstreamAccountRoleGeneral, cfg.ClaudeTrafficRouting.AccountRole(999))

	_, err = model.ParseUpstreamAccountSchedulerConfig(`{"claude_traffic_routing":{"client_limit_mode":"bad"}}`)
	require.Error(t, err)

	_, err = model.ParseUpstreamAccountSchedulerConfig(`{"claude_traffic_routing":{"non_messages_policy":"bad"}}`)
	require.Error(t, err)

	_, err = model.ParseUpstreamAccountSchedulerConfig(`{"claude_traffic_routing":{"account_roles":{"711":"unknown"}}}`)
	require.Error(t, err)

	_, err = model.ParseUpstreamAccountSchedulerConfig(`{"claude_traffic_routing":{"account_roles":{"0":"strict"}}}`)
	require.Error(t, err)
}

func TestUpstreamAccountRouterClaudePoolTrafficRoutingAndAccountRoles(t *testing.T) {
	setupUpstreamAdminTestDB(t)
	ctx := context.Background()

	pool := model.UpstreamAccountPool{
		Name:            "claude-s4-pool",
		Platform:        constant.UpstreamPlatformAnthropic,
		CredentialType:  "mixed",
		Status:          constant.UpstreamStatusActive,
		SchedulerConfig: "{}",
	}
	require.NoError(t, CreateUpstreamAccountPool(&pool))

	// Give strict and general identical priority to verify role tiers take precedence cleanly.
	strictAcc := createClaudeRouterTestAccount(t, "s4-strict", pool.Id, 10)
	generalAcc := createClaudeRouterTestAccount(t, "airk-general", pool.Id, 10)
	redirectAcc := createClaudeRouterTestAccount(t, "probe-redirect", pool.Id, 10)

	updateRouting := func(routing model.ClaudePoolTrafficRoutingConfig) {
		raw, err := common.Marshal(model.UpstreamAccountSchedulerConfig{
			Version:              1,
			Strategy:             "priority_tier",
			PrioritySource:       "account",
			ClaudeTrafficRouting: &routing,
		})
		require.NoError(t, err)
		pool.SchedulerConfig = string(raw)
		require.NoError(t, UpdateUpstreamAccountPool(&pool))
	}

	roles := map[string]string{
		strconv.Itoa(strictAcc.Id):   model.UpstreamAccountRoleStrict,
		strconv.Itoa(generalAcc.Id):  model.UpstreamAccountRoleGeneral,
		strconv.Itoa(redirectAcc.Id): model.UpstreamAccountRoleRedirectOnly,
	}

	updateRouting(model.ClaudePoolTrafficRoutingConfig{
		ClientLimitMode:       dto.ClaudeClientLimitModeHeaderOnly,
		AllowedClients:        []string{dto.ClaudeClientCLI, dto.ClaudeClientVSCode},
		NonMessagesPolicy:     model.ClaudeNonMessagesPolicyRedirect,
		ProbeRedirectEnabled:  true,
		ProbeFallbackToStrict: false,
		SessionMetadata:       true,
		AccountRoles:          roles,
	})

	router, err := NewUpstreamAccountRouter(NewLocalUpstreamAccountLeaseManager(), time.Minute)
	require.NoError(t, err)

	allowCLI := func(mode string, allowed []string) ClaudeClientLimitResult {
		return ClaudeClientLimitResult{Enabled: true, Allowed: true, ClientType: dto.ClaudeClientCLI, Mode: mode}
	}
	rejectCurl := func(mode string, allowed []string) ClaudeClientLimitResult {
		return ClaudeClientLimitResult{Enabled: true, Allowed: false, ClientType: "curl", Mode: mode, Reason: "client_not_allowed"}
	}

	// 1. Official CLI normal request -> picks strict first, excludes redirect_only.
	sel, err := router.Select(ctx, UpstreamAccountSelectionRequest{
		PoolId:                    pool.Id,
		ChannelType:               constant.ChannelTypeAnthropic,
		Model:                     "claude-sonnet-5-5",
		RequestPath:               "/v1/messages",
		EvaluateClaudeClientLimit: allowCLI,
		IsAvailabilityProbe:       func() bool { return false },
	})
	require.NoError(t, err)
	require.Equal(t, strictAcc.Id, sel.Account.Id)
	require.NotNil(t, sel.ClaudeTraffic)
	require.Equal(t, "normal", sel.ClaudeTraffic.TrafficClass)
	require.Equal(t, "allowed", sel.ClaudeTraffic.Action)
	require.Equal(t, model.UpstreamAccountRoleStrict, sel.ClaudeTraffic.AccountRole)
	require.True(t, sel.ClaudeTraffic.SessionMetadata)
	require.NoError(t, sel.Release(ctx))

	// 2. Official CLI failover when strict excluded -> picks general, never redirect_only.
	sel, err = router.Select(ctx, UpstreamAccountSelectionRequest{
		PoolId:                    pool.Id,
		ChannelType:               constant.ChannelTypeAnthropic,
		Model:                     "claude-sonnet-5-5",
		RequestPath:               "/v1/messages",
		ExcludedIds:               map[int]struct{}{strictAcc.Id: {}},
		EvaluateClaudeClientLimit: allowCLI,
		IsAvailabilityProbe:       func() bool { return false },
	})
	require.NoError(t, err)
	require.Equal(t, generalAcc.Id, sel.Account.Id)
	require.Equal(t, model.UpstreamAccountRoleGeneral, sel.ClaudeTraffic.AccountRole)
	require.NoError(t, sel.Release(ctx))

	// If both strict and general excluded for normal traffic -> redirect_only must NOT serve normal traffic.
	_, err = router.Select(ctx, UpstreamAccountSelectionRequest{
		PoolId:                    pool.Id,
		ChannelType:               constant.ChannelTypeAnthropic,
		Model:                     "claude-sonnet-5-5",
		RequestPath:               "/v1/messages",
		ExcludedIds:               map[int]struct{}{strictAcc.Id: {}, generalAcc.Id: {}},
		EvaluateClaudeClientLimit: allowCLI,
		IsAvailabilityProbe:       func() bool { return false },
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "account_role_redirect_only")

	// 3. Non-whitelisted curl -> picks redirect_only first, then general, NEVER strict.
	sel, err = router.Select(ctx, UpstreamAccountSelectionRequest{
		PoolId:                    pool.Id,
		ChannelType:               constant.ChannelTypeAnthropic,
		Model:                     "claude-sonnet-5-5",
		RequestPath:               "/v1/messages",
		EvaluateClaudeClientLimit: rejectCurl,
		IsAvailabilityProbe:       func() bool { return false },
	})
	require.NoError(t, err)
	require.Equal(t, redirectAcc.Id, sel.Account.Id)
	require.Equal(t, "non_whitelisted", sel.ClaudeTraffic.TrafficClass)
	require.Equal(t, "pool_redirected", sel.ClaudeTraffic.Action)
	require.NoError(t, sel.Release(ctx))

	sel, err = router.Select(ctx, UpstreamAccountSelectionRequest{
		PoolId:                    pool.Id,
		ChannelType:               constant.ChannelTypeAnthropic,
		Model:                     "claude-sonnet-5-5",
		RequestPath:               "/v1/messages",
		ExcludedIds:               map[int]struct{}{redirectAcc.Id: {}},
		EvaluateClaudeClientLimit: rejectCurl,
		IsAvailabilityProbe:       func() bool { return false },
	})
	require.NoError(t, err)
	require.Equal(t, generalAcc.Id, sel.Account.Id)
	require.NoError(t, sel.Release(ctx))

	// When both redirect_only & general unavailable -> must return 403 policy error, never hit strict.
	_, err = router.Select(ctx, UpstreamAccountSelectionRequest{
		PoolId:                    pool.Id,
		ChannelType:               constant.ChannelTypeAnthropic,
		Model:                     "claude-sonnet-5-5",
		RequestPath:               "/v1/messages",
		ExcludedIds:               map[int]struct{}{redirectAcc.Id: {}, generalAcc.Id: {}},
		EvaluateClaudeClientLimit: rejectCurl,
		IsAvailabilityProbe:       func() bool { return false },
	})
	var policyErr *UpstreamAccountPoolPolicyError
	require.True(t, errors.As(err, &policyErr), fmt.Sprintf("expected policy error, got %v", err))
	require.Equal(t, http.StatusForbidden, policyErr.StatusCode)
	require.Equal(t, types.ErrorCodeAccessDenied, policyErr.ErrorCode)

	// 4. Availability probe -> picks redirect_only -> general; with fallback=false never touches strict.
	sel, err = router.Select(ctx, UpstreamAccountSelectionRequest{
		PoolId:                    pool.Id,
		ChannelType:               constant.ChannelTypeAnthropic,
		Model:                     "claude-sonnet-5-5",
		RequestPath:               "/v1/messages",
		EvaluateClaudeClientLimit: allowCLI,
		IsAvailabilityProbe:       func() bool { return true },
	})
	require.NoError(t, err)
	require.Equal(t, redirectAcc.Id, sel.Account.Id)
	require.Equal(t, "probe", sel.ClaudeTraffic.TrafficClass)
	require.Equal(t, "probe_redirected", sel.ClaudeTraffic.Action)
	require.NoError(t, sel.Release(ctx))

	_, err = router.Select(ctx, UpstreamAccountSelectionRequest{
		PoolId:                    pool.Id,
		ChannelType:               constant.ChannelTypeAnthropic,
		Model:                     "claude-sonnet-5-5",
		RequestPath:               "/v1/messages",
		ExcludedIds:               map[int]struct{}{redirectAcc.Id: {}, generalAcc.Id: {}},
		EvaluateClaudeClientLimit: allowCLI,
		IsAvailabilityProbe:       func() bool { return true },
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "account_role_strict_probe")

	// With ProbeFallbackToStrict=true -> falls back to strict with action=probe_fallback.
	updateRouting(model.ClaudePoolTrafficRoutingConfig{
		ClientLimitMode:       dto.ClaudeClientLimitModeHeaderOnly,
		AllowedClients:        []string{dto.ClaudeClientCLI},
		NonMessagesPolicy:     model.ClaudeNonMessagesPolicyReject,
		ProbeRedirectEnabled:  true,
		ProbeFallbackToStrict: true,
		AccountRoles:          roles,
	})

	sel, err = router.Select(ctx, UpstreamAccountSelectionRequest{
		PoolId:                    pool.Id,
		ChannelType:               constant.ChannelTypeAnthropic,
		Model:                     "claude-sonnet-5-5",
		RequestPath:               "/v1/messages",
		ExcludedIds:               map[int]struct{}{redirectAcc.Id: {}, generalAcc.Id: {}},
		EvaluateClaudeClientLimit: allowCLI,
		IsAvailabilityProbe:       func() bool { return true },
	})
	require.NoError(t, err)
	require.Equal(t, strictAcc.Id, sel.Account.Id)
	require.Equal(t, "probe_fallback", sel.ClaudeTraffic.Action)
	require.NoError(t, sel.Release(ctx))

	// 5. Non-/v1/messages path with reject policy -> returns HTTP 400 policy error.
	_, err = router.Select(ctx, UpstreamAccountSelectionRequest{
		PoolId:                    pool.Id,
		ChannelType:               constant.ChannelTypeAnthropic,
		Model:                     "claude-sonnet-5-5",
		RequestPath:               "/v1/chat/completions",
		EvaluateClaudeClientLimit: allowCLI,
		IsAvailabilityProbe:       func() bool { return false },
	})
	policyErr = nil
	require.True(t, errors.As(err, &policyErr))
	require.Equal(t, http.StatusBadRequest, policyErr.StatusCode)
	require.Equal(t, types.ErrorCodeInvalidRequest, policyErr.ErrorCode)
}

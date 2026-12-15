package service

import (
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
)

const alphaSearchRequestPath = "/v1/alpha/search"

// ChannelSupportsRequestPath keeps endpoint-specific channel requirements in
// one place so initial distribution, affinity selection, and retries agree.
func ChannelSupportsRequestPath(channel *model.Channel, requestPath string, modelName string) bool {
	if channel == nil {
		return false
	}
	if strings.HasPrefix(requestPath, alphaSearchRequestPath) {
		if channel.CredentialSource == constant.ChannelCredentialSourceAccountPool &&
			(channel.Type == constant.ChannelTypeOpenAI || channel.Type == constant.ChannelTypeCodex) {
			return true
		}
		return channel.GetOtherSettings().SupportsAlphaSearch(channel.Type, modelName)
	}
	if channel.Type == constant.ChannelTypeAdvancedCustom {
		config := channel.GetOtherSettings().AdvancedCustom
		return config != nil && config.SupportsPathForModel(requestPath, modelName)
	}
	if channel.Type == constant.ChannelTypeAnthropic &&
		channel.GetOtherSettings().ClaudeMessagesOnly &&
		!dto.IsClaudeNativeRequestPath(requestPath) {
		return false
	}
	return true
}

// IsBlockedByClaudeMessagesOnly reports whether a non-native request failed to
// find an eligible channel because all available channel(s) for the requested
// group and model restrict ingress to native Claude /v1/messages.
func IsBlockedByClaudeMessagesOnly(c *gin.Context, tokenGroup string, modelName string, requestPath string) bool {
	if dto.IsClaudeNativeRequestPath(requestPath) {
		return false
	}
	modelName = strings.TrimSpace(modelName)
	if modelName == "" {
		return false
	}
	requiredChannelID := common.GetContextKeyInt(c, constant.ContextKeyDoubaoVideo2MaterialChannelId)
	match := func(ch *model.Channel) bool {
		if ch == nil {
			return false
		}
		if requiredChannelID > 0 && ch.Id != requiredChannelID {
			return false
		}
		return ch.Type == constant.ChannelTypeAnthropic && ch.GetOtherSettings().ClaudeMessagesOnly
	}
	candidateModels := []string{modelName}
	if ratio_setting.IsCompactVirtualModel(modelName) {
		baseModel := ratio_setting.BaseModelFromCompactVirtualModel(modelName)
		if baseModel != "" && baseModel != modelName {
			candidateModels = append(candidateModels, baseModel)
		}
	}
	groupMatches := func(group string) bool {
		for _, candidateModel := range candidateModels {
			if model.HasEnabledChannelMatching(group, candidateModel, match) {
				return true
			}
		}
		return false
	}
	if tokenGroup == "auto" {
		if len(setting.GetAutoGroups()) == 0 {
			return false
		}
		userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
		for _, g := range GetUserAutoGroup(userGroup) {
			if groupMatches(g) {
				return true
			}
		}
		return false
	}
	return groupMatches(tokenGroup)
}

func ChannelFilterForRequestPath(requestPath string, modelName string) func(*model.Channel) bool {
	return func(channel *model.Channel) bool {
		return ChannelSupportsRequestPath(channel, requestPath, modelName)
	}
}

// ChannelFilterForContext additionally honors account-scoped material assets.
// Provider material IDs are not portable between channels, so retries must use
// the same channel that created an asset:// reference.
func ChannelFilterForContext(c *gin.Context, requestPath string, modelName string) func(*model.Channel) bool {
	requiredChannelID := common.GetContextKeyInt(c, constant.ContextKeyDoubaoVideo2MaterialChannelId)
	return func(channel *model.Channel) bool {
		if requiredChannelID > 0 && (channel == nil || channel.Id != requiredChannelID) {
			return false
		}
		if !ChannelSupportsRequestPath(channel, requestPath, modelName) {
			return false
		}
		return ChannelAllowsClaudeClientOrCanRedirect(c, channel, requestPath, modelName)
	}
}

type RetryParam struct {
	Ctx          *gin.Context
	TokenGroup   string
	ModelName    string
	Retry        *int
	resetNextTry bool
}

func (p *RetryParam) GetRetry() int {
	if p.Retry == nil {
		return 0
	}
	return *p.Retry
}

func (p *RetryParam) SetRetry(retry int) {
	p.Retry = &retry
}

func (p *RetryParam) IncreaseRetry() {
	if p.resetNextTry {
		p.resetNextTry = false
		return
	}
	if p.Retry == nil {
		p.Retry = new(int)
	}
	*p.Retry++
}

func (p *RetryParam) ResetRetryNextTry() {
	p.resetNextTry = true
}

// CacheGetRandomSatisfiedChannel tries to get a random channel that satisfies the requirements.
// 尝试获取一个满足要求的随机渠道。
//
// For "auto" tokenGroup with cross-group Retry enabled:
// 对于启用了跨分组重试的 "auto" tokenGroup：
//
//   - Each group will exhaust all its priorities before moving to the next group.
//     每个分组会用完所有优先级后才会切换到下一个分组。
//
//   - Uses ContextKeyAutoGroupIndex to track current group index.
//     使用 ContextKeyAutoGroupIndex 跟踪当前分组索引。
//
//   - Uses ContextKeyAutoGroupRetryIndex to track the global Retry count when current group started.
//     使用 ContextKeyAutoGroupRetryIndex 跟踪当前分组开始时的全局重试次数。
//
//   - priorityRetry = Retry - startRetryIndex, represents the priority level within current group.
//     priorityRetry = Retry - startRetryIndex，表示当前分组内的优先级级别。
//
//   - When GetRandomSatisfiedChannel returns nil (priorities exhausted), moves to next group.
//     当 GetRandomSatisfiedChannel 返回 nil（优先级用完）时，切换到下一个分组。
//
// Example flow (2 groups, each with 2 priorities, RetryTimes=3):
// 示例流程（2个分组，每个有2个优先级，RetryTimes=3）：
//
//	Retry=0: GroupA, priority0 (startRetryIndex=0, priorityRetry=0)
//	         分组A, 优先级0
//
//	Retry=1: GroupA, priority1 (startRetryIndex=0, priorityRetry=1)
//	         分组A, 优先级1
//
//	Retry=2: GroupA exhausted → GroupB, priority0 (startRetryIndex=2, priorityRetry=0)
//	         分组A用完 → 分组B, 优先级0
//
//	Retry=3: GroupB, priority1 (startRetryIndex=2, priorityRetry=1)
//	         分组B, 优先级1
func CacheGetRandomSatisfiedChannel(param *RetryParam) (*model.Channel, string, error) {
	return cacheGetRandomSatisfiedChannel(param, nil)
}

func CacheGetRandomSatisfiedChannelFiltered(param *RetryParam, filter func(*model.Channel) bool) (*model.Channel, string, error) {
	return cacheGetRandomSatisfiedChannel(param, filter)
}

func cacheGetRandomSatisfiedChannel(param *RetryParam, filter func(*model.Channel) bool) (*model.Channel, string, error) {
	var channel *model.Channel
	var err error
	selectGroup := param.TokenGroup
	userGroup := common.GetContextKeyString(param.Ctx, constant.ContextKeyUserGroup)

	if param.TokenGroup == "auto" {
		if len(setting.GetAutoGroups()) == 0 {
			return nil, selectGroup, errors.New("auto groups is not enabled")
		}
		autoGroups := GetUserAutoGroup(userGroup)

		// startGroupIndex: the group index to start searching from
		// startGroupIndex: 开始搜索的分组索引
		startGroupIndex := 0
		crossGroupRetry := common.GetContextKeyBool(param.Ctx, constant.ContextKeyTokenCrossGroupRetry)

		if lastGroupIndex, exists := common.GetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex); exists {
			if idx, ok := lastGroupIndex.(int); ok {
				startGroupIndex = idx
			}
		}

		for i := startGroupIndex; i < len(autoGroups); i++ {
			autoGroup := autoGroups[i]
			// Calculate priorityRetry for current group
			// 计算当前分组的 priorityRetry
			priorityRetry := param.GetRetry()
			// If moved to a new group, reset priorityRetry and update startRetryIndex
			// 如果切换到新分组，重置 priorityRetry 并更新 startRetryIndex
			if i > startGroupIndex {
				priorityRetry = 0
			}
			logger.LogDebug(param.Ctx, "Auto selecting group: %s, priorityRetry: %d", autoGroup, priorityRetry)

			if filter == nil {
				channel, _ = model.GetRandomSatisfiedChannel(autoGroup, param.ModelName, priorityRetry)
			} else {
				channel, _ = model.GetRandomSatisfiedChannelFiltered(autoGroup, param.ModelName, priorityRetry, filter)
			}
			if channel == nil {
				// Current group has no available channel for this model, try next group
				// 当前分组没有该模型的可用渠道，尝试下一个分组
				logger.LogDebug(param.Ctx, "No available channel in group %s for model %s at priorityRetry %d, trying next group", autoGroup, param.ModelName, priorityRetry)
				// 重置状态以尝试下一个分组
				common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, i+1)
				common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupRetryIndex, 0)
				// Reset retry counter so outer loop can continue for next group
				// 重置重试计数器，以便外层循环可以为下一个分组继续
				param.SetRetry(0)
				continue
			}
			common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroup, autoGroup)
			selectGroup = autoGroup
			logger.LogDebug(param.Ctx, "Auto selected group: %s", autoGroup)

			// Prepare state for next retry
			// 为下一次重试准备状态
			if crossGroupRetry && priorityRetry >= common.RetryTimes {
				// Current group has exhausted all retries, prepare to switch to next group
				// This request still uses current group, but next retry will use next group
				// 当前分组已用完所有重试次数，准备切换到下一个分组
				// 本次请求仍使用当前分组，但下次重试将使用下一个分组
				logger.LogDebug(param.Ctx, "Current group %s retries exhausted (priorityRetry=%d >= RetryTimes=%d), preparing switch to next group for next retry", autoGroup, priorityRetry, common.RetryTimes)
				common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, i+1)
				// Reset retry counter so outer loop can continue for next group
				// 重置重试计数器，以便外层循环可以为下一个分组继续
				param.SetRetry(0)
				param.ResetRetryNextTry()
			} else {
				// Stay in current group, save current state
				// 保持在当前分组，保存当前状态
				common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, i)
			}
			break
		}
	} else {
		if filter == nil {
			channel, err = model.GetRandomSatisfiedChannel(param.TokenGroup, param.ModelName, param.GetRetry())
		} else {
			channel, err = model.GetRandomSatisfiedChannelFiltered(param.TokenGroup, param.ModelName, param.GetRetry(), filter)
		}
		if err != nil {
			return nil, param.TokenGroup, err
		}
	}
	return channel, selectGroup, nil
}

package model

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

func IsChannelEnabledForGroupModel(group string, modelName string, channelID int) bool {
	if group == "" || modelName == "" || channelID <= 0 {
		return false
	}
	if !common.MemoryCacheEnabled {
		return isChannelEnabledForGroupModelDB(group, modelName, channelID)
	}

	channelSyncLock.RLock()
	defer channelSyncLock.RUnlock()

	if group2model2channels == nil {
		return false
	}

	if isChannelIDInList(group2model2channels[group][modelName], channelID) {
		return true
	}
	normalized := ratio_setting.FormatMatchingModelName(modelName)
	if normalized != "" && normalized != modelName {
		return isChannelIDInList(group2model2channels[group][normalized], channelID)
	}
	return false
}

func IsChannelEnabledForAnyGroupModel(groups []string, modelName string, channelID int) bool {
	if len(groups) == 0 {
		return false
	}
	for _, g := range groups {
		if IsChannelEnabledForGroupModel(g, modelName, channelID) {
			return true
		}
	}
	return false
}

func isChannelEnabledForGroupModelDB(group string, modelName string, channelID int) bool {
	var count int64
	err := DB.Model(&Ability{}).
		Where(commonGroupCol+" = ? and model = ? and channel_id = ? and enabled = ?", group, modelName, channelID, true).
		Count(&count).Error
	if err == nil && count > 0 {
		return true
	}
	normalized := ratio_setting.FormatMatchingModelName(modelName)
	if normalized == "" || normalized == modelName {
		return false
	}
	count = 0
	err = DB.Model(&Ability{}).
		Where(commonGroupCol+" = ? and model = ? and channel_id = ? and enabled = ?", group, normalized, channelID, true).
		Count(&count).Error
	return err == nil && count > 0
}

func isChannelIDInList(list []int, channelID int) bool {
	for _, id := range list {
		if id == channelID {
			return true
		}
	}
	return false
}

// HasEnabledChannelMatching reports whether group has at least one enabled
// channel serving modelName (or its normalized matching name) that satisfies match.
func HasEnabledChannelMatching(group string, modelName string, match func(*Channel) bool) bool {
	if group == "" || modelName == "" || match == nil {
		return false
	}
	if !common.MemoryCacheEnabled {
		return hasEnabledChannelMatchingDB(group, modelName, match)
	}

	channelSyncLock.RLock()
	defer channelSyncLock.RUnlock()

	if group2model2channels == nil || channelsIDM == nil {
		return false
	}

	channelIDs := group2model2channels[group][modelName]
	if len(channelIDs) == 0 {
		normalized := ratio_setting.FormatMatchingModelName(modelName)
		if normalized != "" && normalized != modelName {
			channelIDs = group2model2channels[group][normalized]
		}
	}
	for _, id := range channelIDs {
		ch, ok := channelsIDM[id]
		if ok && ch != nil && ch.Status == common.ChannelStatusEnabled && match(ch) {
			return true
		}
	}
	return false
}

func hasEnabledChannelMatchingDB(group string, modelName string, match func(*Channel) bool) bool {
	if commonGroupCol == "" {
		initCol()
	}
	load := func(name string) ([]Ability, error) {
		var abilities []Ability
		err := DB.Where(commonGroupCol+" = ? and model = ? and enabled = ?", group, name, true).
			Find(&abilities).Error
		return abilities, err
	}

	abilities, err := load(modelName)
	if err != nil {
		return false
	}
	if len(abilities) == 0 {
		normalized := ratio_setting.FormatMatchingModelName(modelName)
		if normalized != "" && normalized != modelName {
			abilities, err = load(normalized)
			if err != nil {
				return false
			}
		}
	}
	seen := make(map[int]struct{}, len(abilities))
	for _, ability := range abilities {
		if _, exists := seen[ability.ChannelId]; exists {
			continue
		}
		seen[ability.ChannelId] = struct{}{}
		ch, err := GetChannelById(ability.ChannelId, true)
		if err != nil || ch == nil || ch.Status != common.ChannelStatusEnabled {
			continue
		}
		if match(ch) {
			return true
		}
	}
	return false
}

package ratio_setting

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestClaude5PricingDefaults(t *testing.T) {
	InitRatioSettings()
	for _, tc := range []struct {
		model       string
		inputUSD    float64
		cacheRead   float64
		cacheCreate float64
	}{
		{"claude-opus-5-6", 4, 0.05, 1.25},
		{"claude-sonnet-5-6", 2, 0.05, 1.25},
		{"claude-opus-5-5", 4, 0.05, 1.25},
		{"claude-sonnet-5-5", 2, 0.05, 1.25},
		{"claude-haiku-5-5", 0.1, 0.1, 1.25},
		{"claude-fable-5-2", 8, 0.025, 1.25},
		{"claude-fable-5-1", 10, 0.025, 1.25},
		{"claude-fable-5", 10, 0.1, 2},
		{"claude-opus-5", 5, 0.1, 1.25},
		{"claude-sonnet-5", 2, 0.1, 1.25},
	} {
		t.Run(tc.model, func(t *testing.T) {
			ratio, ok := modelRatioMap.Get(tc.model)
			require.True(t, ok)
			require.InDelta(t, tc.inputUSD, ratio*2, 1e-9)
			require.Equal(t, 5.0, GetCompletionRatio(tc.model))
			readRatio, ok := GetCacheRatio(tc.model)
			require.True(t, ok)
			require.InDelta(t, tc.cacheRead, readRatio, 1e-9)
			createRatio, ok := GetCreateCacheRatio(tc.model)
			require.True(t, ok)
			require.InDelta(t, tc.cacheCreate, createRatio, 1e-9)
		})
	}
}

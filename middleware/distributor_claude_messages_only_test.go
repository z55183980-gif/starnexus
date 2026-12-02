package middleware

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupClaudeMessagesOnlyTestDB(t *testing.T, channels []model.Channel) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Ability{}))

	originalDB := model.DB
	originalMemoryCache := common.MemoryCacheEnabled
	originalUsingSQLite := common.UsingSQLite
	originalUsingPostgres := common.UsingPostgreSQL
	originalUsingMySQL := common.UsingMySQL

	model.DB = db
	common.UsingSQLite = true
	common.UsingPostgreSQL = false
	common.UsingMySQL = false
	common.MemoryCacheEnabled = true
	model.InitColumnNames()

	t.Cleanup(func() {
		model.DB = originalDB
		common.MemoryCacheEnabled = originalMemoryCache
		common.UsingSQLite = originalUsingSQLite
		common.UsingPostgreSQL = originalUsingPostgres
		common.UsingMySQL = originalUsingMySQL
	})

	for i := range channels {
		ch := channels[i]
		require.NoError(t, db.Create(&ch).Error)
		require.NoError(t, ch.AddAbilities(db))
	}
	model.InitChannelCache()
}

func runDistributeRequest(t *testing.T, method, path, body, usingGroup, userGroup string, specificChannelID string) (*httptest.ResponseRecorder, int) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	require.NoError(t, i18n.Init())

	selectedChannelID := 0
	recorder := httptest.NewRecorder()
	router := gin.New()
	router.Use(func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyUsingGroup, usingGroup)
		common.SetContextKey(c, constant.ContextKeyUserGroup, userGroup)
		if specificChannelID != "" {
			common.SetContextKey(c, constant.ContextKeyTokenSpecificChannelId, specificChannelID)
		}
		c.Next()
	})
	router.Use(Distribute())
	router.Any("/*any", func(c *gin.Context) {
		selectedChannelID = common.GetContextKeyInt(c, constant.ContextKeyChannelId)
		c.JSON(http.StatusOK, gin.H{"channel_id": selectedChannelID})
	})

	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recorder, req)
	return recorder, selectedChannelID
}

func TestDistributeClaudeMessagesOnlyRejectsNonNativeFormatsWith400(t *testing.T) {
	prio := int64(100)
	nativeOnly := model.Channel{
		Id:               92,
		Name:             "Claude测试-V3.0",
		Type:             constant.ChannelTypeAnthropic,
		Key:              "sk-ant-test",
		Status:           common.ChannelStatusEnabled,
		Group:            "Claude-V14独立测试,满血CLAUDE",
		Models:           "claude-sonnet-5-5,claude-opus-5-5",
		Priority:         &prio,
		CredentialSource: constant.ChannelCredentialSourceKey,
	}
	nativeOnly.SetSetting(dto.ChannelSettings{PassThroughBodyEnabled: true})
	nativeOnly.SetOtherSettings(dto.ChannelOtherSettings{ClaudeMessagesOnly: true})

	setupClaudeMessagesOnlyTestDB(t, []model.Channel{nativeOnly})

	// 1. Native /v1/messages succeeds and selects channel 92
	rec, selectedID := runDistributeRequest(
		t,
		http.MethodPost,
		"/v1/messages",
		`{"model":"claude-sonnet-5-5","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`,
		"满血CLAUDE",
		"满血CLAUDE",
		"",
	)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, 92, selectedID)

	// 2. Non-native endpoints all fail fast at StarNexus with HTTP 400 invalid_request_error
	nonNativeCases := []struct {
		name string
		path string
		body string
	}{
		{
			name: "openai chat completions",
			path: "/v1/chat/completions",
			body: `{"model":"claude-sonnet-5-5","messages":[{"role":"user","content":"hi"}]}`,
		},
		{
			name: "playground chat completions",
			path: "/pg/chat/completions",
			body: `{"model":"claude-sonnet-5-5","messages":[{"role":"user","content":"hi"}]}`,
		},
		{
			name: "openai responses",
			path: "/v1/responses",
			body: `{"model":"claude-sonnet-5-5","input":"hi"}`,
		},
		{
			name: "openai responses compact",
			path: "/v1/responses/compact",
			body: `{"model":"claude-sonnet-5-5","input":"hi"}`,
		},
		{
			name: "gemini generateContent",
			path: "/v1beta/models/claude-sonnet-5-5:generateContent",
			body: `{"contents":[{"parts":[{"text":"hi"}]}]}`,
		},
	}

	for _, memoryCache := range []bool{true, false} {
		common.MemoryCacheEnabled = memoryCache
		for _, tc := range nonNativeCases {
			t.Run(tc.name, func(t *testing.T) {
				rec, selectedID := runDistributeRequest(
					t,
					http.MethodPost,
					tc.path,
					tc.body,
					"满血CLAUDE",
					"满血CLAUDE",
					"",
				)
				require.Equal(t, http.StatusBadRequest, rec.Code)
				require.Zero(t, selectedID)
				require.Contains(t, rec.Body.String(), `"code":"invalid_request"`)
				require.Contains(t, rec.Body.String(), "/v1/messages")
				require.Contains(t, rec.Body.String(), "claude-sonnet-5-5")
			})
		}
	}

	// 3. Explicit channel selection also returns HTTP 400 with /v1/messages guidance
	common.MemoryCacheEnabled = true
	recExplicit, selectedExplicit := runDistributeRequest(
		t,
		http.MethodPost,
		"/v1/chat/completions",
		`{"model":"claude-sonnet-5-5","messages":[{"role":"user","content":"hi"}]}`,
		"满血CLAUDE",
		"满血CLAUDE",
		"92",
	)
	require.Equal(t, http.StatusBadRequest, recExplicit.Code)
	require.Zero(t, selectedExplicit)
	require.Contains(t, recExplicit.Body.String(), "/v1/messages")

	// 4. Auto group mode also returns HTTP 400 when only native-only channel exists
	originalAutoGroups := setting.AutoGroups2JsonString()
	require.NoError(t, setting.UpdateAutoGroupsByJsonString(`["满血CLAUDE","default"]`))
	t.Cleanup(func() {
		_ = setting.UpdateAutoGroupsByJsonString(originalAutoGroups)
	})
	recAuto, selectedAuto := runDistributeRequest(
		t,
		http.MethodPost,
		"/v1/chat/completions",
		`{"model":"claude-sonnet-5-5","messages":[{"role":"user","content":"hi"}]}`,
		"auto",
		"满血CLAUDE",
		"",
	)
	require.Equal(t, http.StatusBadRequest, recAuto.Code)
	require.Zero(t, selectedAuto)
	require.Contains(t, recAuto.Body.String(), "/v1/messages")

	// 5. Truly missing model still returns HTTP 503 model_not_found
	recMissing, _ := runDistributeRequest(
		t,
		http.MethodPost,
		"/v1/chat/completions",
		`{"model":"claude-nonexistent-99","messages":[{"role":"user","content":"hi"}]}`,
		"满血CLAUDE",
		"满血CLAUDE",
		"",
	)
	require.Equal(t, http.StatusServiceUnavailable, recMissing.Code)
	require.Contains(t, recMissing.Body.String(), `"code":"model_not_found"`)
}

func TestDistributeClaudeMessagesOnlyFallsBackToCompatibleChannelWhenAvailable(t *testing.T) {
	highPrio := int64(100)
	lowPrio := int64(10)

	nativeOnly := model.Channel{
		Id:               92,
		Name:             "Claude-Native-Only",
		Type:             constant.ChannelTypeAnthropic,
		Key:              "sk-ant-native",
		Status:           common.ChannelStatusEnabled,
		Group:            "mixed",
		Models:           "claude-sonnet-5-5",
		Priority:         &highPrio,
		CredentialSource: constant.ChannelCredentialSourceKey,
	}
	nativeOnly.SetOtherSettings(dto.ChannelOtherSettings{ClaudeMessagesOnly: true})

	compatible := model.Channel{
		Id:               99,
		Name:             "Claude-Compatible",
		Type:             constant.ChannelTypeAnthropic,
		Key:              "sk-ant-compat",
		Status:           common.ChannelStatusEnabled,
		Group:            "mixed",
		Models:           "claude-sonnet-5-5",
		Priority:         &lowPrio,
		CredentialSource: constant.ChannelCredentialSourceKey,
	}

	setupClaudeMessagesOnlyTestDB(t, []model.Channel{nativeOnly, compatible})

	for _, cacheEnabled := range []bool{true, false} {
		t.Run("memory_cache="+strconv.FormatBool(cacheEnabled), func(t *testing.T) {
			common.MemoryCacheEnabled = cacheEnabled
			// Native /v1/messages prefers higher-priority channel #92
			recNative, selectedNative := runDistributeRequest(
				t,
				http.MethodPost,
				"/v1/messages",
				`{"model":"claude-sonnet-5-5","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`,
				"mixed",
				"mixed",
				"",
			)
			require.Equal(t, http.StatusOK, recNative.Code)
			require.Equal(t, 92, selectedNative)

			// OpenAI /v1/chat/completions skips #92 and routes to #99
			recCompat, selectedCompat := runDistributeRequest(
				t,
				http.MethodPost,
				"/v1/chat/completions",
				`{"model":"claude-sonnet-5-5","messages":[{"role":"user","content":"hi"}]}`,
				"mixed",
				"mixed",
				"",
			)
			require.Equal(t, http.StatusOK, recCompat.Code)
			require.Equal(t, 99, selectedCompat)

			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
			common.SetContextKey(c, constant.ContextKeyUsingGroup, "mixed")
			allowProtocol := func(*model.Channel) bool { return true }
			channel, apiErr := SelectChannelForModelFiltered(c, nativeOnly.Models, allowProtocol)
			require.Nil(t, apiErr)
			require.Equal(t, compatible.Id, channel.Id)

			common.SetContextKey(c, constant.ContextKeyTokenSpecificChannelId, "92")
			_, apiErr = SelectChannelForModelFiltered(c, nativeOnly.Models, allowProtocol)
			require.NotNil(t, apiErr)
			require.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
			require.Contains(t, apiErr.Error(), "/v1/messages")
		})
	}
}

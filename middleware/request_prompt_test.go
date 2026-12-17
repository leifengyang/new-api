package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestRequestPromptRejectionKeepsWireMetadata(t *testing.T) {
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := database.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, database.AutoMigrate(&model.Log{}, &model.RequestPrompt{}))
	previousDB, previousLogDB := model.DB, model.LOG_DB
	model.DB, model.LOG_DB = database, database
	common.OptionMapRWMutex.Lock()
	previousOptions := common.OptionMap
	common.OptionMap = map[string]string{model.RequestPromptCaptureKey: "true"}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptions
		common.OptionMapRWMutex.Unlock()
		require.NoError(t, sqlDB.Close())
	})

	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("id", 7)
		c.Set(common.RequestIdKey, "capture-rejected-stream")
	})
	router.Use(CaptureRequestPrompt())
	router.POST("/v1/responses", func(c *gin.Context) {
		c.Set("original_model", "test-model")
		c.Set(common.UpstreamRequestIdKey, "trace-123")
		abortWithOpenAiMessage(c, http.StatusServiceUnavailable, "No eligible channel", types.ErrorCode("model_not_found"))
	})
	request := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"test-model","stream":true,"input":"hello"}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, service.FlushRequestPrompts(ctx))

	var log model.Log
	require.NoError(t, database.Where("request_id = ?", "capture-rejected-stream").First(&log).Error)
	assert.Equal(t, http.StatusServiceUnavailable, response.Code)
	assert.True(t, log.IsStream)
	assert.Equal(t, "test-model", log.ModelName)
	assert.Equal(t, "trace-123", log.UpstreamRequestId)
	assert.Equal(t, 0, log.Quota)
	metadata, err := common.StrToMap(log.Other)
	require.NoError(t, err)
	assert.Equal(t, "/v1/responses", metadata["request_path"])
	assert.Equal(t, "model_not_found", metadata["error_code"])
}

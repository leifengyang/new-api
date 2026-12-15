package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenBillingGrants(t *testing.T) {
	_, identity, user := setupAdminUserTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Token{}))
	body := fmt.Sprintf(`{"id":%d,"username":"managed-user","group":"default","billing_api_enabled":true}`, user.Id)
	apply := func(proof string) *httptest.ResponseRecorder {
		return adminUserRequest(http.MethodPut, "/api/user/", body, proof, identity, common.RoleAdminUser, nil, UpdateUser)
	}
	require.Equal(t, http.StatusForbidden, apply("").Code)
	assert.False(t, model.BillingUserEnabled(user.Id))
	key := seedToken(t, model.DB, user.Id, "private", "billinggranttest")
	edit := func(access any) bool {
		data := map[string]any{"id": key.Id, "name": "private", "unlimited_quota": true, "expired_time": -1, "status": 1}
		if access != nil {
			data["billing_access"] = access
		}
		ctx, rec := newAuthenticatedContext(t, http.MethodPut, "/api/token/", data, user.Id)
		UpdateToken(ctx)
		return decodeAPIResponse(t, rec).Success
	}
	a := model.BillingAccess{Balance: "account", Usage: "token", Details: true}
	assert.False(t, edit(a))
	op := service.VerificationOperation{Scope: service.VerificationScopeAdminUserUpdate, Context: []byte(fmt.Sprintf(`{"user_id":%d}`, user.Id))}
	proof := issueSecurityEnrollmentProof(t, identity, op, service.VerificationMethodPassword)
	response := apply(proof)
	require.True(t, model.BillingUserEnabled(user.Id), response.Body.String())
	require.True(t, edit(a))
	require.True(t, edit(nil))
	assert.False(t, edit(model.BillingAccess{Usage: "invalid"}))
	stored, err := model.GetTokenByIds(key.Id, user.Id)
	require.NoError(t, err)
	assert.Equal(t, a, stored.BillingAccess)
	require.True(t, edit(model.BillingAccess{}))
	stored, err = model.GetTokenByIds(key.Id, user.Id)
	require.NoError(t, err)
	assert.Empty(t, stored.BillingAccess)
}

func TestOpenBillingMatrix(t *testing.T) {
	for _, tc := range []struct {
		name, env string
		kind      common.DatabaseType
	}{{"sqlite", "", common.DatabaseTypeSQLite}, {"mysql", "BILLING_MYSQL_DSN", common.DatabaseTypeMySQL}, {"postgres", "BILLING_POSTGRES_DSN", common.DatabaseTypePostgreSQL}} {
		t.Run(tc.name, func(t *testing.T) {
			dsn := os.Getenv(tc.env)
			if tc.env != "" && dsn == "" {
				t.Skip("no external test database")
			}
			db0, log0, opts := model.DB, model.LOG_DB, common.OptionMap
			mainType, logType := common.MainDatabaseType(), common.LogDatabaseType()
			enabled, redis, master, unit := common.LogConsumeEnabled, common.RedisEnabled, common.IsMasterNode, common.QuotaPerUnit
			t.Cleanup(func() {
				model.DB, model.LOG_DB, common.OptionMap = db0, log0, opts
				common.SetDatabaseTypes(mainType, logType)
				common.LogConsumeEnabled, common.RedisEnabled, common.IsMasterNode, common.QuotaPerUnit = enabled, redis, master, unit
			})
			common.LogConsumeEnabled, common.RedisEnabled, common.IsMasterNode, common.QuotaPerUnit = false, false, true, 500000
			common.OptionMap = map[string]string{}
			common.SetDatabaseTypes(tc.kind, tc.kind)
			t.Setenv("LOG_SQL_DSN", "")
			db, _ := newAuditTestDatabase(t, tc.name, dsn)
			model.DB = db
			require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.UserSubscription{}, &model.BillingEntry{}))
			require.NoError(t, model.InitLogDB())
			model.LOG_DB, _ = newAuditTestDatabase(t, tc.name, dsn)
			versionSQL := "SELECT version()"
			if tc.name == "sqlite" {
				versionSQL = "SELECT sqlite_version()"
			}
			var version string
			require.NoError(t, db.Raw(versionSQL).Scan(&version).Error)
			t.Log(version)
			owner := model.User{Username: "owner", Quota: 120000, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, AffCode: "owner"}
			require.NoError(t, db.Create(&owner).Error)
			token := seedToken(t, db, owner.Id, "reader", "readbillingtest")
			r := gin.New()
			for _, path := range []string{"balance", "requests/:request_id", "tasks/:task_id", "usage", "summary"} {
				r.GET("/v1/billing/"+path, middleware.BillingAuth(), OpenBilling)
			}
			get := func(path string, code int) string {
				t.Helper()
				req := httptest.NewRequest(http.MethodGet, "/v1/billing/"+path, nil)
				req.Header.Set("Authorization", "Bearer sk-"+token.Key)
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)
				require.Equal(t, code, w.Code, w.Body.String())
				return w.Body.String()
			}
			get("balance", 403)
			common.OptionMap["BillingAPIEnabled"] = "true"
			get("balance", 403)
			require.NoError(t, db.Model(&owner).Update("billing_api_enabled", true).Error)
			get("balance", 403)
			token.BillingAccess = model.BillingAccess{Balance: "token", Usage: "token"}
			require.NoError(t, token.Update())
			assert.NotContains(t, get("balance", 200), `"account"`)
			get("summary", 403)
			get("usage", 403)
			begin := func(id string, tid int) *gin.Context {
				c, _ := newAuthenticatedContext(t, http.MethodPost, "/v1/chat/completions", nil, owner.Id)
				c.Set(common.RequestIdKey, id)
				model.BeginBillingEntry(c, owner.Id, tid, "demo", true)
				require.NotNil(t, model.CurrentBillingEntry(c))
				return c
			}
			c := begin("first", token.Id)
			assert.Contains(t, get("requests/first", 200), `"cost":null`)
			model.RecordConsumeLog(c, owner.Id, model.RecordConsumeLogParams{TokenId: token.Id, Quota: 6250, PromptTokens: 9, CompletionTokens: 3, ChannelId: 88, IsStream: true})
			model.FailBillingEntry(c)
			common.QuotaPerUnit = 1000000
			result := get("requests/first", 200)
			assert.Contains(t, result, `"usd":"0.0125"`)
			assert.Contains(t, result, `"total_tokens":12`)
			assert.NotContains(t, result, "channel")
			assert.Equal(t, result, get("requests/first", 200))
			other := begin("other", token.Id+1)
			model.FailBillingEntry(other)
			get("requests/other", 404)
			get("requests/missing", 404)
			task := begin("async", token.Id)
			model.BindBillingTask(task, "task_test", 50000, "wallet", "SUBMITTED")
			assert.Contains(t, get("tasks/task_test", 200), `"pending"`)
			model.FinishBillingTask(owner.Id, token.Id, "task_test", "SUCCESS", 30000)
			model.FinishBillingTask(owner.Id, token.Id, "task_test", "FAILURE", 0)
			result = get("tasks/task_test", 200)
			assert.Contains(t, result, `"partial_refunded"`)
			assert.Contains(t, result, `"refunded_usd":"0.02"`)
			assert.Equal(t, result, get("requests/async", 200))
			task = begin("failed", token.Id)
			model.BindBillingTask(task, "task_fail", 10000, "wallet", "SUBMITTED")
			model.FinishBillingTask(owner.Id, token.Id, "task_fail", "FAILURE", 0)
			assert.Contains(t, get("tasks/task_fail", 200), `"refunded"`)
			token.BillingAccess = model.BillingAccess{Balance: "account", Usage: "token", Summary: true, Details: true}
			require.NoError(t, token.Update())
			assert.Contains(t, get("balance", 200), `"remaining_quota":120000`)
			get("usage?page_size=501", 400)
			get("summary?start_time=1", 400)
			assert.Contains(t, get("usage?page_size=1", 200), `"total":3`)
			assert.Contains(t, get("usage?status=refunded", 200), `"total":1`)
			result = get("summary", 200)
			assert.Contains(t, result, `"net_cost_usd":"0.0425"`)
			assert.Contains(t, result, `"total_refund_usd":"0.03"`)
			token.BillingAccess.Usage = "account"
			require.NoError(t, token.Update())
			get("requests/other", 200)
			require.NoError(t, db.Create(&model.BillingEntry{RequestID: "foreign", UserID: owner.Id + 1, TokenID: token.Id + 10}).Error)
			get("requests/foreign", 404)
			assert.Contains(t, get("usage", 200), `"total":4`)
			// The projection must follow the actual wallet, including asynchronous refunds,
			// rather than guessing from token usage or from a stale estimate in the log.
			reserve := func(id string) (*gin.Context, *relaycommon.RelayInfo) {
				ctx := begin(id, token.Id)
				info := &relaycommon.RelayInfo{RequestId: id, UserId: owner.Id, TokenId: token.Id, TokenKey: token.Key, TokenUnlimited: true, ForcePreConsume: true}
				info.UserSetting.BillingPreference = "wallet_only"
				require.Nil(t, service.PreConsumeBilling(ctx, 2000, info))
				return ctx, info
			}
			paid, info := reserve("wallet")
			require.NoError(t, service.SettleBilling(paid, info, 1200))
			model.RecordConsumeLog(paid, owner.Id, model.RecordConsumeLogParams{TokenId: token.Id, Quota: 2000})
			assert.Contains(t, get("requests/wallet", 200), `"quota":1200`)
			assert.Contains(t, get("balance", 200), `"remaining_quota":118800`)
			failed, info := reserve("rollback")
			info.Billing.Refund(failed)
			model.FailBillingEntry(failed)
			require.Eventually(t, func() bool {
				var row model.BillingEntry
				var fresh model.Token
				return db.Where("request_id = ?", "rollback").First(&row).Error == nil && row.Status == "refunded" && row.Refunded == 2000 && db.First(&fresh, token.Id).Error == nil && fresh.UsedQuota == 1200
			}, 3*time.Second, 20*time.Millisecond)
			assert.Contains(t, get("balance", 200), `"remaining_quota":118800`)
			require.NoError(t, db.Model(&owner).Update("billing_api_enabled", false).Error)
			get("requests/first", 403)
			require.NoError(t, db.Model(token).Update("expired_time", 1).Error)
			get("balance", 401)
		})
	}
}

package model

import (
	"fmt"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// BillingAccess is read from the primary database, never from relay caches.
type BillingAccess struct {
	Balance string `json:"balance"`
	Usage   string `json:"usage"`
	Details bool   `json:"details"`
	Summary bool   `json:"summary"`
}

func (a BillingAccess) Valid() bool {
	valid := func(s string) bool { return s == "" || s == "token" || s == "account" }
	return valid(a.Balance) && valid(a.Usage) && (a.Usage != "" || (!a.Details && !a.Summary))
}

type BillingLimits struct {
	Enabled             bool
	RPM, Days, PageSize int
}

var billingMax = map[string]int{"BillingAPIRPM": 10000, "BillingAPIDays": 366, "BillingAPIPageSize": 500}

func BillingOptions() BillingLimits {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	get := func(key string, fallback int) int {
		n, err := strconv.Atoi(common.OptionMap[key])
		if err != nil || n < 1 || n > billingMax[key] {
			return fallback
		}
		return n
	}
	return BillingLimits{common.OptionMap["BillingAPIEnabled"] == "true", get("BillingAPIRPM", 120), get("BillingAPIDays", 31), get("BillingAPIPageSize", 100)}
}

func BillingUserEnabled(userID int) bool {
	if userID <= 0 {
		return false
	}
	var user User
	return DB.Select("billing_api_enabled").Where("status = ?", common.UserStatusEnabled).First(&user, userID).Error == nil && user.BillingAPIEnabled
}

func validateBillingOption(key, value string) error {
	if key == "BillingAPIEnabled" && value != "true" && value != "false" {
		return fmt.Errorf("invalid Billing API switch")
	}
	if limit, ok := billingMax[key]; ok {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > limit {
			return fmt.Errorf("%s must be between 1 and %d", key, limit)
		}
	}
	return nil
}

// Store conversion at charge time so a display change cannot rewrite history.
type BillingUnits struct {
	Unit     string `gorm:"type:varchar(64)"`
	Currency string `gorm:"type:varchar(16)"`
	Rate     string `gorm:"type:varchar(64)"`
}

func CurrentBillingUnits() BillingUnits {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return BillingUnits{
		Unit:     strconv.FormatFloat(common.QuotaPerUnit, 'f', -1, 64),
		Currency: operation_setting.GetQuotaDisplayType(),
		Rate:     strconv.FormatFloat(operation_setting.GetUsdToCurrencyRate(operation_setting.USDExchangeRate), 'f', -1, 64),
	}
}

func (u BillingUnits) Valid() bool {
	unit, err := decimal.NewFromString(u.Unit)
	if err != nil || !unit.IsPositive() {
		return false
	}
	rate, err := decimal.NewFromString(u.Rate)
	return err == nil && rate.IsPositive()
}

// A projection, not a second wallet. No prompt, upstream ID, key or channel.
type BillingEntry struct {
	ID                          int64  `gorm:"primaryKey"`
	RequestID                   string `gorm:"type:varchar(64);uniqueIndex"`
	TaskID                      string `gorm:"type:varchar(191);index"`
	UserID                      int    `gorm:"index:idx_bapi_user_time,priority:1"`
	TokenID                     int    `gorm:"index:idx_bapi_token_time,priority:1"`
	CreatedAt                   int64  `gorm:"index:idx_bapi_user_time,priority:2;index:idx_bapi_token_time,priority:2"`
	UpdatedAt                   int64
	ModelName                   string `gorm:"type:varchar(255)"`
	Source                      string `gorm:"type:varchar(24)"`
	Status                      string `gorm:"type:varchar(24)"`
	Stream                      bool
	InputTokens, OutputTokens   int64
	Precharged, Quota, Refunded int64
	SettledQuota                *int64 `gorm:"-"`
	BillingUnits                `gorm:"embedded"`
}

const billingContext = "billing_api_entry"

func billingWrite(err error) {
	if err != nil {
		common.SysError(common.LogText("Billing API projection failed: %v", err))
	}
}

func BeginBillingEntry(c *gin.Context, userID, tokenID int, modelName string, stream bool) {
	if c == nil || tokenID <= 0 || !BillingOptions().Enabled || !BillingUserEnabled(userID) {
		return
	}
	if _, exists := c.Get(billingContext); exists {
		return
	}
	id := c.GetString(common.RequestIdKey)
	if id == "" {
		return
	}
	e := &BillingEntry{
		RequestID: id, UserID: userID, TokenID: tokenID,
		ModelName: modelName, Stream: stream, Source: "wallet",
		Status: "pending", BillingUnits: CurrentBillingUnits(),
	}
	if err := DB.Create(e).Error; err != nil {
		billingWrite(err)
		return
	}
	c.Set(billingContext, e)
}

func CurrentBillingEntry(c *gin.Context) *BillingEntry {
	if c == nil {
		return nil
	}
	v, _ := c.Get(billingContext)
	e, _ := v.(*BillingEntry)
	return e
}

func (e *BillingEntry) pending() *gorm.DB {
	return DB.Model(&BillingEntry{}).Where("id = ? AND status = ?", e.ID, "pending")
}

func (e *BillingEntry) savePending() {
	billingWrite(e.pending().Select("task_id", "precharged", "source", "model_name", "stream").Updates(e).Error)
}

func (e *BillingEntry) Finish(status string, net int64) {
	if e == nil || net < 0 {
		return
	}
	refund := max(e.Precharged-net, 0)
	if refund > 0 {
		status = "partial_refunded"
		if net == 0 {
			status = "refunded"
		}
	}
	billingWrite(e.pending().Updates(map[string]any{
		"quota": net, "refunded": refund, "status": status, "source": e.Source,
		"model_name": e.ModelName, "stream": e.Stream, "task_id": e.TaskID,
		"input_tokens": e.InputTokens, "output_tokens": e.OutputTokens, "precharged": e.Precharged,
	}).Error)
}

func captureBillingUsage(c *gin.Context, params RecordConsumeLogParams) {
	e := CurrentBillingEntry(c)
	if e == nil || e.TaskID != "" || c.GetBool("billing_settlement_error") {
		return
	}
	e.InputTokens = int64(params.PromptTokens)
	e.OutputTokens = int64(params.CompletionTokens)
	e.Stream = e.Stream || params.IsStream
	if e.ModelName == "" {
		e.ModelName = params.ModelName
	}
	net := int64(params.Quota)
	if e.SettledQuota != nil {
		net = *e.SettledQuota
	}
	status := "completed"
	if c.GetBool("billing_failure_fee") {
		status = "failed"
	}
	e.Finish(status, net)
}

func BindBillingTask(c *gin.Context, taskID string, quota int, source, status string) {
	e := CurrentBillingEntry(c)
	if e == nil || taskID == "" {
		return
	}
	bound := e.TaskID == taskID
	e.TaskID = taskID
	e.Precharged = int64(quota)
	if source != "" {
		e.Source = source
	}
	if !bound {
		e.savePending()
	}
	if status == "SUCCESS" || status == "FAILURE" {
		if e.SettledQuota != nil {
			e.finishTask(status, *e.SettledQuota)
			return
		}
		FinishBillingTask(e.UserID, e.TokenID, taskID, status, quota)
	}
}

func FinishBillingTask(userID, tokenID int, taskID, status string, quota int) {
	if DB == nil || taskID == "" || tokenID <= 0 || (status != "SUCCESS" && status != "FAILURE") {
		return
	}
	var e BillingEntry
	result := DB.Where("user_id = ? AND token_id = ? AND task_id = ? AND status = ?", userID, tokenID, taskID, "pending").Limit(1).Find(&e)
	if result.RowsAffected == 0 && result.Error == nil {
		return
	}
	if result.Error != nil {
		billingWrite(result.Error)
		return
	}
	e.finishTask(status, int64(quota))
}

func (e *BillingEntry) finishTask(status string, quota int64) {
	state := "completed"
	if status == "FAILURE" {
		state = "failed"
	}
	e.Finish(state, quota)
}

func FailBillingEntry(c *gin.Context) {
	if e := CurrentBillingEntry(c); e != nil && !c.GetBool("billing_refunding") && !c.GetBool("billing_settlement_error") {
		e.Finish("failed", 0)
	}
}

// Same transaction as the wallet credit; legacy charges have no projection.
func applyBillingCredit(tx *gorm.DB, userID int, requestID string, credit int64) error {
	var row BillingEntry
	result := lockForUpdate(tx).Where("user_id = ? AND request_id = ?", userID, requestID).Limit(1).Find(&row)
	if result.Error != nil || result.RowsAffected == 0 {
		return result.Error
	}
	if credit <= 0 || credit > row.Quota {
		billingWrite(fmt.Errorf("inconsistent billing credit for %s", requestID))
		return nil
	}
	status := "partial_refunded"
	if row.Quota == credit {
		status = "refunded"
	}
	return tx.Model(&row).Updates(map[string]any{"quota": row.Quota - credit, "refunded": row.Refunded + credit, "status": status}).Error
}

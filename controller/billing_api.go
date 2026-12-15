package controller

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

func setBillingAccess(c *gin.Context, t *model.Token, a *model.BillingAccess) bool {
	if a == nil || *a == t.BillingAccess {
		return true
	}
	if !a.Valid() || (*a != (model.BillingAccess{}) && !model.BillingUserEnabled(t.UserId)) {
		common.ApiErrorT(c, "Invalid parameters")
		return false
	}
	t.BillingAccess = *a
	return true
}

func billingError(c *gin.Context, code int, msg string) {
	c.AbortWithStatusJSON(code, gin.H{"success": false, "error": msg})
}

func billingOK(c *gin.Context, v any) { c.JSON(http.StatusOK, gin.H{"success": true, "data": v}) }

func billingUnavailable(c *gin.Context) {
	billingError(c, http.StatusServiceUnavailable, "billing_unavailable")
}

// Only explicit public fields are serialized. No raw log or private task payloads.
func OpenBilling(c *gin.Context) {
	value, _ := c.Get("billing_token")
	t, ok := value.(*model.Token)
	limits := model.BillingOptions()
	if !ok || t == nil || !limits.Enabled || !t.BillingAccess.Valid() || !model.BillingUserEnabled(t.UserId) {
		billingError(c, 403, "billing_forbidden")
		return
	}
	access := t.BillingAccess
	path := strings.TrimPrefix(c.FullPath(), "/v1/billing/")
	if path == "balance" {
		if access.Balance == "" {
			billingError(c, 403, "billing_forbidden")
			return
		}
		billingBalance(c, t)
		return
	}
	if access.Usage == "" || (path == "usage" && !access.Details) || (path == "summary" && !access.Summary) {
		billingError(c, 403, "billing_forbidden")
		return
	}
	db := model.DB.WithContext(c.Request.Context()).Model(&model.BillingEntry{}).Where("user_id = ?", t.UserId)
	if access.Usage != "account" {
		db = db.Where("token_id = ?", t.Id)
	}
	if request, task := c.Param("request_id"), c.Param("task_id"); request != "" || task != "" {
		if request != "" {
			db = db.Where("request_id = ?", request)
		} else {
			db = db.Where("task_id = ?", task)
		}
		var row model.BillingEntry
		err := db.Order("id desc").Take(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && (request != "" && request != row.RequestID || task != "" && task != row.TaskID) {
			billingError(c, 404, "not_found")
			return
		}
		if err != nil {
			billingUnavailable(c)
			return
		}
		if !row.BillingUnits.Valid() {
			billingUnavailable(c)
			return
		}
		billingOK(c, billingRow(row))
		return
	}
	if path != "usage" && path != "summary" {
		billingError(c, 404, "not_found")
		return
	}
	page, err1 := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, err2 := strconv.Atoi(c.DefaultQuery("page_size", strconv.Itoa(min(20, limits.PageSize))))
	now := common.GetTimestamp()
	span := int64(limits.Days) * 86400
	end, err3 := strconv.ParseInt(c.DefaultQuery("end_time", strconv.FormatInt(now, 10)), 10, 64)
	start, err4 := strconv.ParseInt(c.DefaultQuery("start_time", strconv.FormatInt(end-span+1, 10)), 10, 64)
	invalidPage := err1 != nil || err2 != nil || page < 1 || page > 1000000 || size < 1 || size > limits.PageSize
	invalidTime := err3 != nil || err4 != nil || start < 0 || end < start || end-start >= span
	if invalidPage || invalidTime || len(c.Query("model")) > 255 || len(c.Query("request_id")) > 64 {
		billingError(c, 400, "invalid_query")
		return
	}
	db = db.Where("created_at BETWEEN ? AND ?", start, end)
	if id := c.Query("request_id"); id != "" {
		db = db.Where("request_id = ?", id)
	}
	if name := c.Query("model"); name != "" {
		db = db.Where("model_name = ?", name)
	}
	switch status := c.Query("status"); status {
	case "":
	case "completed", "failed", "pending", "refunded", "partial_refunded":
		db = db.Where("status = ?", status)
	default:
		billingError(c, 400, "invalid_query")
		return
	}
	if path == "summary" {
		billingSummary(c, db)
		return
	}
	var total int64
	var rows []model.BillingEntry
	if db.Count(&total).Error != nil || db.Order("created_at desc, id desc").Offset((page-1)*size).Limit(size).Find(&rows).Error != nil {
		billingUnavailable(c)
		return
	}
	items := make([]gin.H, 0, len(rows))
	for _, row := range rows {
		if !row.BillingUnits.Valid() {
			billingUnavailable(c)
			return
		}
		items = append(items, billingRow(row))
	}
	billingOK(c, gin.H{"total": total, "items": items, "page": page, "page_size": size})
}

func usdFor(units model.BillingUnits, q int64) decimal.Decimal {
	// All public responses validate the conversion snapshot before formatting.
	unit := decimal.RequireFromString(units.Unit)
	return decimal.NewFromInt(q).DivRound(unit, 18)
}

func amount(units model.BillingUnits, q int64) gin.H {
	usd := usdFor(units, q)
	rate := decimal.RequireFromString(units.Rate)
	display := usd.Mul(rate)
	if units.Currency == "TOKENS" {
		display = decimal.NewFromInt(q)
	}
	return gin.H{"quota": q, "usd": usd.String(), "display": display.String(), "currency": units.Currency}
}

func billingRow(e model.BillingEntry) gin.H {
	row := gin.H{
		"request_id": e.RequestID, "status": e.Status, "model": e.ModelName,
		"created_at": e.CreatedAt, "updated_at": e.UpdatedAt, "billing_source": e.Source,
		"stream": e.Stream, "cost": nil,
		"usage": gin.H{"input_tokens": e.InputTokens, "output_tokens": e.OutputTokens, "total_tokens": e.InputTokens + e.OutputTokens},
	}
	if e.TaskID != "" {
		row["task_id"] = e.TaskID
	}
	row["precharged_usd"] = usdFor(e.BillingUnits, e.Precharged).String()
	if e.Status != "pending" {
		row["cost"] = amount(e.BillingUnits, e.Quota)
		row["refunded_usd"] = usdFor(e.BillingUnits, e.Refunded).String()
	}
	return row
}

func billingBalance(c *gin.Context, t *model.Token) {
	u := model.CurrentBillingUnits()
	if !u.Valid() {
		billingUnavailable(c)
		return
	}
	balance := func(q int64, unlimited bool) gin.H {
		if unlimited {
			return gin.H{"unlimited": true}
		}
		cost := amount(u, q)
		return gin.H{"unlimited": false, "remaining_quota": q, "remaining_usd": cost["usd"], "remaining_display": cost["display"]}
	}
	data := gin.H{"currency": u.Currency, "exchange_rate": u.Rate, "quota_per_unit": decimal.RequireFromString(u.Unit).InexactFloat64(), "token": balance(int64(t.RemainQuota), t.UnlimitedQuota)}
	if t.BillingAccess.Balance == "account" {
		q, err := model.GetUserQuota(t.UserId, false)
		if err != nil {
			billingUnavailable(c)
			return
		}
		data["account"] = balance(int64(q), false)
		subs, err := model.GetAllActiveUserSubscriptions(t.UserId)
		if err != nil {
			billingUnavailable(c)
			return
		}
		plans := make([]gin.H, 0, len(subs))
		for _, s := range subs {
			if sub := s.Subscription; sub != nil {
				item := balance(max(sub.AmountTotal-sub.AmountUsed, 0), sub.AmountTotal == 0)
				item["end_time"] = sub.EndTime
				item["plan_id"] = sub.PlanId
				plans = append(plans, item)
			}
		}
		data["subscriptions"] = plans
	}
	billingOK(c, data)
}

func billingSummary(c *gin.Context, db *gorm.DB) {
	var groups []struct {
		ModelName, Unit, Status       string
		Requests, Tokens, Net, Refund int64
	}
	err := db.Select("model_name, unit, status, COUNT(*) AS requests, SUM(input_tokens + output_tokens) AS tokens, SUM(quota) AS net, SUM(refunded) AS refund").Group("model_name, unit, status").Order("model_name").Scan(&groups).Error
	if err != nil {
		billingUnavailable(c)
		return
	}
	type byModel struct {
		Model    string          `json:"model"`
		Requests int64           `json:"requests"`
		Net      decimal.Decimal `json:"net_cost_usd"`
	}
	models := []byModel{}
	var count, failed, pending, tokens int64
	net, refund := decimal.Zero, decimal.Zero
	for _, g := range groups {
		u := model.BillingUnits{Unit: g.Unit, Rate: "1"}
		if !u.Valid() {
			billingUnavailable(c)
			return
		}
		cost := usdFor(u, g.Net)
		net = net.Add(cost)
		refund = refund.Add(usdFor(u, g.Refund))
		tokens += g.Tokens
		count += g.Requests
		switch g.Status {
		case "failed", "refunded":
			failed += g.Requests
		case "pending":
			pending += g.Requests
		}
		if len(models) == 0 || models[len(models)-1].Model != g.ModelName {
			models = append(models, byModel{Model: g.ModelName})
		}
		m := &models[len(models)-1]
		m.Requests += g.Requests
		m.Net = m.Net.Add(cost)
	}
	billingOK(c, gin.H{
		"total_requests": count, "failed_requests": failed, "pending_requests": pending,
		"successful_requests": count - failed - pending, "total_tokens": tokens,
		"total_cost_usd": net.Add(refund).String(), "net_cost_usd": net.String(),
		"total_refund_usd": refund.String(), "models": models,
	})
}

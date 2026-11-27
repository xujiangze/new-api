package controller

import (
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

// The promotion star view and reconciliation details are administrator-only
// reads. Promoter endpoints never return these rows or record IDs.

type promotionStarReconciliationTotals struct {
	promotionStarTotals
	CommissionEarned   string `json:"commission_earned"`
	CommissionReversed string `json:"commission_reversed"`
}

type promotionStarProfileView struct {
	model.PromotionStarProfile
	Username    string                        `json:"username"`
	DisplayName string                        `json:"display_name"`
	UserDeleted bool                          `json:"user_deleted"`
	AutoPolicy  model.PromotionStarAutoPolicy `json:"auto_policy"`
}

func promotionStarProfileViews(profiles []model.PromotionStarProfile) ([]promotionStarProfileView, error) {
	ids := make([]int, 0, len(profiles))
	for _, profile := range profiles {
		ids = append(ids, profile.UserID)
	}
	names, err := model.GetPromotionStarUserNames(ids)
	if err != nil {
		return nil, err
	}
	policies, err := model.ListPromotionStarAutoPolicies(ids)
	if err != nil {
		return nil, err
	}
	views := make([]promotionStarProfileView, 0, len(profiles))
	for _, profile := range profiles {
		name, found := names[profile.UserID]
		policy, configured := policies[profile.UserID]
		if !configured {
			policy.UserID = profile.UserID
		}
		views = append(views, promotionStarProfileView{PromotionStarProfile: profile, Username: name.Username, DisplayName: name.DisplayName, UserDeleted: !found, AutoPolicy: policy})
	}
	return views, nil
}

// An original record ID is a request, task, drawing or subscription order ID,
// optionally carrying its event prefix. It never contains whitespace.
func promotionStarRecord(raw string) (string, bool) {
	record := strings.TrimSpace(raw)
	if record == "" || len(record) > 128 || strings.ContainsFunc(record, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return "", false
	}
	return record, true
}

func ListPromotionStarReconciliationEvents(c *gin.Context) {
	userID, _, ok := promotionStarTarget(c)
	if !ok {
		return
	}
	query, page, ok := promotionStarQuery(c, true, "invitee_user_id", "kind", "source", "state", "record", "rule_id")
	if !ok {
		return
	}
	filter := model.PromotionStarEventQuery{UserID: userID, Kind: c.Query("kind"), Source: c.Query("source"), State: c.Query("state"),
		FromMS: query.FromMS, ToMS: query.ToMS, Offset: query.Offset, Limit: query.Limit}
	if raw := c.Query("invitee_user_id"); raw != "" {
		inviteeID, err := strconv.Atoi(raw)
		if err != nil || inviteeID <= 0 {
			promotionStarError(c, model.ErrPromotionStarInvalid)
			return
		}
		filter.InviteeUserID = inviteeID
	}
	if raw := c.Query("rule_id"); raw != "" {
		ruleID, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || ruleID <= 0 {
			promotionStarError(c, model.ErrPromotionStarInvalid)
			return
		}
		filter.RuleID = ruleID
	}
	if raw := c.Query("record"); raw != "" {
		record, valid := promotionStarRecord(raw)
		if !valid {
			promotionStarError(c, model.ErrPromotionStarInvalid)
			return
		}
		filter.Record = record
	}
	if filter.Kind != "" && filter.Kind != model.PromotionStarKindConsumption && filter.Kind != model.PromotionStarKindRefund ||
		filter.Source != "" && filter.Source != model.PromotionStarSourceWalletUsage && filter.Source != model.PromotionStarSourceSubscriptionBalance ||
		filter.State != "" && filter.State != model.PromotionStarEventProcessed && filter.State != model.PromotionStarEventIgnored &&
			filter.State != model.PromotionStarEventReview && filter.State != model.PromotionStarEventPending && filter.State != model.PromotionStarEventProvisional {
		promotionStarError(c, model.ErrPromotionStarInvalid)
		return
	}
	items, total, err := model.ListPromotionStarReconciliationEvents(filter)
	if err != nil {
		promotionStarError(c, err)
		return
	}
	page.Items, page.Total = items, total
	common.ApiSuccess(c, page)
}

func ListPromotionStarAdjustments(c *gin.Context) {
	userID, _, ok := promotionStarTarget(c)
	if !ok {
		return
	}
	query, page, ok := promotionStarQuery(c, true)
	if !ok {
		return
	}
	items, total, err := model.ListPromotionStarAdjustments(userID, query)
	if err != nil {
		promotionStarError(c, err)
		return
	}
	page.Items, page.Total = items, total
	common.ApiSuccess(c, page)
}

func GetPromotionStarReconciliation(c *gin.Context) {
	userID, _, ok := promotionStarTarget(c)
	if !ok {
		return
	}
	query, _, ok := promotionStarQuery(c, true)
	if !ok {
		return
	}
	result, err := model.GetPromotionStarReconciliation(userID, query)
	if err != nil {
		promotionStarError(c, err)
		return
	}
	details, err := promotionStarQuotaTotals(result.Details.ConsumptionQuota, result.Details.RefundQuota, result.Details.CommissionQuota, result.Details.ReversalQuota, result.Details.AdjustmentQuota, result.Details.NetCommissionQuota)
	if err != nil {
		promotionStarError(c, err)
		return
	}
	summary, err := promotionStarQuotaTotals(result.Summary.ConsumptionQuota, result.Summary.RefundQuota, result.Summary.CommissionQuota, result.Summary.ReversalQuota, result.Summary.AdjustmentQuota, result.Summary.NetCommissionQuota)
	if err != nil {
		promotionStarError(c, err)
		return
	}
	detailTotals := promotionStarReconciliationTotals{promotionStarTotals: details,
		CommissionEarned: result.Details.CommissionQuota, CommissionReversed: result.Details.ReversalQuota}
	summaryTotals := promotionStarReconciliationTotals{promotionStarTotals: summary,
		CommissionEarned: result.Summary.CommissionQuota, CommissionReversed: result.Summary.ReversalQuota}
	mismatched := make([]string, 0)
	for _, field := range []struct{ name, details, summary string }{
		{"wallet_consumption", details.WalletConsumption, summary.WalletConsumption},
		{"wallet_refund", details.WalletRefund, summary.WalletRefund},
		{"wallet_net", details.WalletNet, summary.WalletNet},
		{"commission", details.Commission, summary.Commission},
		{"commission_earned", detailTotals.CommissionEarned, summaryTotals.CommissionEarned},
		{"commission_reversed", detailTotals.CommissionReversed, summaryTotals.CommissionReversed},
		{"adjustment", details.Adjustment, summary.Adjustment},
		{"commission_net", details.CommissionNet, summary.CommissionNet},
	} {
		if field.details != field.summary {
			mismatched = append(mismatched, field.name)
		}
	}
	common.ApiSuccess(c, gin.H{
		"details": detailTotals, "summary": summaryTotals, "mismatched": mismatched,
		"counts": result.Counts, "stable": result.Stable,
	})
}

// LookupPromotionStarRecord finds the commission determination of one original
// record across all promoters, so verification can start from a request log.
func LookupPromotionStarRecord(c *gin.Context) {
	if _, ok := promotionStarActor(c, true); !ok {
		return
	}
	if _, _, ok := promotionStarQuery(c, false, "record"); !ok {
		return
	}
	record, valid := promotionStarRecord(c.Query("record"))
	if !valid {
		promotionStarError(c, model.ErrPromotionStarInvalid)
		return
	}
	items, total, err := model.ListPromotionStarReconciliationEvents(model.PromotionStarEventQuery{Record: record, Limit: 100})
	if err != nil {
		promotionStarError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": items, "total": total})
}

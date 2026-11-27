package controller

import (
	"errors"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// Both the historical queue and all-filtered previews use this strict schema.
// Unlike summary pages, omitted dates mean all history, never the last 30 days.
func promotionStarReviewFilters(fields map[string]common.RawMessage) (model.PromotionStarEventQuery, error) {
	query := model.PromotionStarEventQuery{UnresolvedOnly: true}
	var startDate, endDate string
	for key, raw := range fields {
		switch key {
		case "user_id", "invitee_user_id":
			var id int
			if common.GetJsonType(raw) != "number" || common.Unmarshal(raw, &id) != nil || id <= 0 {
				return query, model.ErrPromotionStarInvalid
			}
			if key == "user_id" {
				query.UserID = id
			} else {
				query.InviteeUserID = id
			}
		case "start_date", "end_date", "kind", "source", "reason", "state":
			var value string
			if common.GetJsonType(raw) != "string" || common.Unmarshal(raw, &value) != nil || value == "" {
				return query, model.ErrPromotionStarInvalid
			}
			switch key {
			case "start_date":
				startDate = value
			case "end_date":
				endDate = value
			case "kind":
				query.Kind = value
			case "source":
				query.Source = value
			case "reason":
				query.Reason = value
			case "state":
				query.State = value
			}
		default:
			return query, model.ErrPromotionStarInvalid
		}
	}
	if (startDate == "") != (endDate == "") {
		return query, model.ErrPromotionStarInvalid
	}
	if startDate != "" {
		location, err := time.LoadLocation("Asia/Shanghai")
		if err != nil {
			return query, err
		}
		start, err := time.ParseInLocation(time.DateOnly, startDate, location)
		if err != nil {
			return query, model.ErrPromotionStarInvalid
		}
		end, err := time.ParseInLocation(time.DateOnly, endDate, location)
		if err != nil {
			return query, model.ErrPromotionStarInvalid
		}
		end = end.AddDate(0, 0, 1)
		if start.UnixMilli() <= 0 || !start.Before(end) || end.After(start.AddDate(0, 0, 366)) {
			return query, model.ErrPromotionStarInvalid
		}
		query.FromMS, query.ToMS = start.UnixMilli(), end.UnixMilli()
	}
	return query, model.ValidatePromotionStarReviewFilters(query)
}

func promotionStarReviewQuery(c *gin.Context) (model.PromotionStarEventQuery, *promotionStarPage, bool) {
	query := model.PromotionStarEventQuery{}
	params, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil {
		promotionStarError(c, model.ErrPromotionStarInvalid)
		return query, nil, false
	}
	page := &promotionStarPage{Page: 1, PageSize: 20}
	fields := make(map[string]common.RawMessage)
	for key, values := range params {
		if len(values) != 1 || values[0] == "" {
			promotionStarError(c, model.ErrPromotionStarInvalid)
			return query, nil, false
		}
		value := values[0]
		if key == "p" || key == "page_size" {
			number, err := strconv.Atoi(value)
			if err != nil || number < 1 || key == "p" && number > 1000000 || key == "page_size" && number > 100 {
				promotionStarError(c, model.ErrPromotionStarInvalid)
				return query, nil, false
			}
			if key == "p" {
				page.Page = number
			} else {
				page.PageSize = number
			}
			continue
		}
		if key == "user_id" || key == "invitee_user_id" {
			id, err := strconv.Atoi(value)
			if err != nil || id <= 0 {
				promotionStarError(c, model.ErrPromotionStarInvalid)
				return query, nil, false
			}
			fields[key], err = common.Marshal(id)
		} else {
			fields[key], err = common.Marshal(value)
		}
		if err != nil {
			promotionStarError(c, err)
			return query, nil, false
		}
	}
	query, err = promotionStarReviewFilters(fields)
	if err != nil {
		promotionStarError(c, err)
		return query, nil, false
	}
	query.Offset, query.Limit = (page.Page-1)*page.PageSize, page.PageSize
	return query, page, true
}

func PreviewPromotionStarReviewBatch(c *gin.Context) {
	identity, ok := promotionStarActor(c, true)
	if !ok {
		return
	}
	contentType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || contentType != "application/json" || c.Request.URL.RawQuery != "" {
		promotionStarError(c, model.ErrPromotionStarInvalid)
		return
	}
	var fields map[string]common.RawMessage
	if err := common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, 32*1024), &fields); err != nil || fields == nil {
		promotionStarError(c, model.ErrPromotionStarInvalid)
		return
	}
	for key := range fields {
		if !slices.Contains([]string{"selection", "event_ids", "filters", "action", "reason"}, key) {
			promotionStarError(c, model.ErrPromotionStarInvalid)
			return
		}
	}
	var input model.PromotionStarReviewBatchPreviewInput
	if common.GetJsonType(fields["selection"]) != "string" || common.Unmarshal(fields["selection"], &input.Selection) != nil ||
		common.GetJsonType(fields["action"]) != "string" || common.Unmarshal(fields["action"], &input.Action) != nil ||
		common.GetJsonType(fields["reason"]) != "string" || common.Unmarshal(fields["reason"], &input.Reason) != nil {
		promotionStarError(c, model.ErrPromotionStarInvalid)
		return
	}
	if input.Selection == "ids" {
		if common.GetJsonType(fields["event_ids"]) != "array" || common.Unmarshal(fields["event_ids"], &input.EventIDs) != nil {
			promotionStarError(c, model.ErrPromotionStarInvalid)
			return
		}
	} else if input.Selection != "filter" || fields["event_ids"] != nil {
		promotionStarError(c, model.ErrPromotionStarInvalid)
		return
	}
	filterFields := make(map[string]common.RawMessage)
	if raw, present := fields["filters"]; present {
		if common.GetJsonType(raw) != "object" || common.Unmarshal(raw, &filterFields) != nil {
			promotionStarError(c, model.ErrPromotionStarInvalid)
			return
		}
	}
	input.Filters, err = promotionStarReviewFilters(filterFields)
	if err != nil {
		promotionStarError(c, err)
		return
	}
	result, err := model.PreviewPromotionStarReviewBatch(identity, input)
	if err != nil {
		promotionStarError(c, err)
		return
	}
	common.ApiSuccess(c, result)
	model.RecordOperationAuditLog(c.GetInt("id"), c.GetInt("role"), "Promotion Star review batch preview", c.ClientIP(), "promotion_star.review_batch.preview", map[string]any{
		"batch_id": result.Batch.ID, "total": result.Batch.Total, "eligible_count": result.Batch.EligibleCount,
		"ineligible_count": result.Batch.IneligibleCount, "action": result.Batch.Action, "promoter_user_id": input.Filters.UserID,
	}, auditOperatorInfo(c), nil, c)
	markAuditLogged(c)
}

func GetPromotionStarReviewBatch(c *gin.Context) {
	identity, ok := promotionStarActor(c, true)
	if !ok {
		return
	}
	batchID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || batchID <= 0 {
		promotionStarError(c, model.ErrPromotionStarInvalid)
		return
	}
	_, page, ok := promotionStarQuery(c, false)
	if !ok {
		return
	}
	result, err := model.GetPromotionStarReviewBatch(identity, batchID, page.Page, page.PageSize)
	if err != nil {
		promotionStarError(c, err)
		return
	}
	common.ApiSuccess(c, result)
}

func ExecutePromotionStarReviewBatch(c *gin.Context) {
	if _, ok := promotionStarActor(c, true); !ok {
		return
	}
	batchID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || batchID <= 0 {
		promotionStarError(c, model.ErrPromotionStarInvalid)
		return
	}
	payload, ok := promotionStarMutationContext(c, service.VerificationScopePromotionStarReviewBatch, "batch_id", batchID)
	if !ok {
		return
	}
	var input service.PromotionStarReviewBatchContext
	if common.Unmarshal(payload, &input) != nil {
		promotionStarError(c, model.ErrPromotionStarInvalid)
		return
	}
	authorization := middleware.RequireSecurityProof(c, service.VerificationOperation{Scope: service.VerificationScopePromotionStarReviewBatch, Context: payload})
	if authorization == nil {
		return
	}
	result, err := model.ExecutePromotionStarReviewBatch(c.Request.Context(), authorization, model.PromotionStarReviewBatchExecuteInput{
		BatchID: batchID, SnapshotHash: input.SnapshotHash, Action: input.Action, Reason: input.Reason,
	})
	if result == nil {
		if errors.Is(err, model.ErrPromotionStarReviewBatchExpired) {
			common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("Verification flow expired"), gin.H{"code": "PROMOTION_STAR_BATCH_EXPIRED"})
			return
		}
		promotionStarError(c, err)
		return
	}
	success := err == nil && result.Batch.FailCount == 0 && result.Batch.RemainingCount == 0
	if success {
		common.ApiSuccess(c, result)
	} else {
		// A partial batch is never represented as a clean outer success. The
		// immutable snapshot and committed checkpoints remain available to poll.
		code := "PROMOTION_STAR_BATCH_PARTIAL"
		if err != nil {
			code = "PROMOTION_STAR_BATCH_PAUSED"
			if !errors.Is(err, c.Request.Context().Err()) {
				_ = c.Error(err)
			}
		}
		common.ApiErrorStatus(c, http.StatusOK, common.NewMessage("Please try again later."), gin.H{"code": code, "data": result})
	}
	params := map[string]any{
		"batch_id": result.Batch.ID, "action": result.Batch.Action, "total": result.Batch.Total, "processed_count": result.Batch.ProcessedCount,
		"success_count": result.Batch.SuccessCount, "skip_count": result.Batch.SkipCount, "fail_count": result.Batch.FailCount, "remaining_count": result.Batch.RemainingCount,
	}
	model.RecordOperationAuditLog(c.GetInt("id"), c.GetInt("role"), "Promotion Star batch review", c.ClientIP(), "promotion_star.review_batch.execute", params,
		auditOperatorInfo(c), &model.AuditRequestInfo{Method: c.Request.Method, Route: c.FullPath(), Path: c.FullPath(), Status: c.Writer.Status(), Success: success}, c)
	markAuditLogged(c)
}

func GetPromotionStarAutoReviewPolicy(c *gin.Context) {
	userID, _, ok := promotionStarTarget(c)
	if !ok {
		return
	}
	if _, ok := promotionStarActor(c, true); !ok {
		return
	}
	if _, _, ok := promotionStarQuery(c, false); !ok {
		return
	}
	policy, err := model.GetPromotionStarAutoPolicy(userID)
	if err != nil {
		promotionStarError(c, err)
		return
	}
	common.ApiSuccess(c, policy)
}

func SetPromotionStarAutoReviewPolicy(c *gin.Context) {
	if _, ok := promotionStarActor(c, true); !ok {
		return
	}
	userID, err := strconv.Atoi(c.Param("user_id"))
	if err != nil || userID <= 0 {
		promotionStarError(c, model.ErrPromotionStarInvalid)
		return
	}
	payload, ok := promotionStarMutationContext(c, service.VerificationScopePromotionStarAutoReview, "user_id", userID)
	if !ok {
		return
	}
	var input service.PromotionStarAutoReviewContext
	if common.Unmarshal(payload, &input) != nil {
		promotionStarError(c, model.ErrPromotionStarInvalid)
		return
	}
	authorization := middleware.RequireSecurityProof(c, service.VerificationOperation{Scope: service.VerificationScopePromotionStarAutoReview, Context: payload})
	if authorization == nil {
		return
	}
	policy, err := model.SetPromotionStarAutoPolicyForAdmin(authorization, model.PromotionStarAutoPolicyInput{
		UserID: userID, Enabled: input.Enabled, ExpectedVersion: input.ExpectedVersion, Reason: input.Reason,
	})
	if err != nil {
		promotionStarError(c, err)
		return
	}
	common.ApiSuccess(c, policy)
	model.RecordOperationAuditLog(c.GetInt("id"), c.GetInt("role"), "Promotion Star automatic review policy update", c.ClientIP(), "promotion_star.auto_review.update",
		map[string]any{"target_user_id": userID, "enabled": policy.Enabled, "version": policy.Version}, auditOperatorInfo(c), nil, c)
	markAuditLogged(c)
}

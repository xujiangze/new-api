package model

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const (
	PromotionStarReviewBatchLimit = 1000
	PromotionStarReviewBatchTTL   = 10 * time.Minute

	PromotionStarReviewActionConfirm = "confirm"
	PromotionStarReviewActionExclude = "exclude"

	PromotionStarReviewBatchPreview   = "preview"
	PromotionStarReviewBatchRunning   = "running"
	PromotionStarReviewBatchPaused    = "paused"
	PromotionStarReviewBatchCompleted = "completed"

	PromotionStarReviewResultPending = "pending"
	PromotionStarReviewResultSuccess = "success"
	PromotionStarReviewResultSkip    = "skip"
	PromotionStarReviewResultFail    = "fail"
)

var ErrPromotionStarReviewBatchExpired = errors.New("promotion star review preview has expired")

// PromotionStarReviewBatch stores immutable authorization intent separately from
// the execution checkpoint. Session and proof identifiers never leave the model.
// It only changes the reconciliation outbox; it cannot debit or credit a wallet.
type PromotionStarReviewBatch struct {
	ID               int64  `json:"id" gorm:"primaryKey"`
	OwnerID          int    `json:"-" gorm:"not null;index"`
	SessionID        string `json:"-" gorm:"type:varchar(64);not null"`
	UserAuthVersion  int64  `json:"-" gorm:"not null"`
	SessionVersion   int64  `json:"-" gorm:"not null"`
	Selection        string `json:"-" gorm:"type:varchar(16);not null"`
	FiltersJSON      string `json:"-" gorm:"type:text;not null"`
	SnapshotHash     string `json:"snapshot_hash" gorm:"type:char(64);not null"`
	Action           string `json:"action" gorm:"type:varchar(16);not null"`
	Reason           string `json:"reason" gorm:"type:text;not null"`
	Status           string `json:"status" gorm:"type:varchar(16);not null"`
	ExpiresAtMS      int64  `json:"expires_at_ms" gorm:"not null"`
	CreatedAtMS      int64  `json:"created_at_ms" gorm:"not null"`
	AuthorizedAtMS   int64  `json:"authorized_at_ms" gorm:"not null"`
	Total            int    `json:"total" gorm:"not null"`
	EligibleCount    int    `json:"eligible_count" gorm:"not null"`
	IneligibleCount  int    `json:"ineligible_count" gorm:"not null"`
	ConsumptionQuota string `json:"consumption_quota" gorm:"type:text;not null"`
	RefundQuota      string `json:"refund_quota" gorm:"type:text;not null"`
	ProcessedCount   int    `json:"processed_count" gorm:"not null"`
	SuccessCount     int    `json:"success_count" gorm:"not null"`
	SkipCount        int    `json:"skip_count" gorm:"not null"`
	FailCount        int    `json:"fail_count" gorm:"not null"`
	RemainingCount   int    `json:"remaining_count" gorm:"not null"`
	ActiveProofID    int64  `json:"-" gorm:"not null"`
	RunExpiresAtMS   int64  `json:"-" gorm:"not null"`
	UpdatedAtMS      int64  `json:"-" gorm:"not null"`
}

// Snapshot fields never change after preview. Only the result checkpoint changes,
// atomically with the event transition and the parent batch's outcome counts.
type PromotionStarReviewBatchItem struct {
	ID               int64  `json:"id" gorm:"primaryKey"`
	BatchID          int64  `json:"-" gorm:"not null;uniqueIndex:,composite:batch_event,priority:1;index:,composite:batch_position,priority:1"`
	Position         int    `json:"-" gorm:"not null;index:,composite:batch_position,priority:2"`
	EventID          int64  `json:"event_id" gorm:"not null;uniqueIndex:,composite:batch_event,priority:2"`
	EventKey         string `json:"event_key" gorm:"type:varchar(128);not null"`
	OriginalEventKey string `json:"original_event_key" gorm:"type:varchar(128);not null"`
	OriginalEventID  int64  `json:"-" gorm:"not null"`
	UserID           int    `json:"user_id" gorm:"not null"`
	InviteeUserID    int    `json:"invitee_user_id" gorm:"not null"`
	Kind             string `json:"kind" gorm:"type:varchar(16);not null"`
	Source           string `json:"source" gorm:"type:varchar(32);not null"`
	State            string `json:"state" gorm:"type:varchar(16);not null"`
	Quota            string `json:"quota" gorm:"type:text;not null"`
	SettledAtMS      int64  `json:"settled_at_ms" gorm:"not null"`
	UpdatedAtMS      int64  `json:"updated_at_ms" gorm:"not null"`
	RuleID           int64  `json:"-" gorm:"not null"`
	RateBPS          int    `json:"-" gorm:"not null"`
	ReviewReason     string `json:"-" gorm:"type:text;not null"`
	EvidenceHash     string `json:"-" gorm:"type:char(64);not null"`
	CanConfirm       bool   `json:"can_confirm" gorm:"not null"`
	Eligible         bool   `json:"eligible" gorm:"not null"`
	IneligibleReason string `json:"ineligible_reason" gorm:"type:varchar(64);not null"`
	Result           string `json:"result" gorm:"type:varchar(16);not null"`
	ResultCode       string `json:"result_code" gorm:"type:varchar(64);not null"`
	ResultState      string `json:"result_state" gorm:"type:varchar(16);not null"`
	ProcessedAtMS    int64  `json:"processed_at_ms" gorm:"not null"`
}

type PromotionStarReviewBatchPreviewInput struct {
	Selection string
	EventIDs  []int64
	Filters   PromotionStarEventQuery
	Action    string
	Reason    string
}

type PromotionStarReviewBatchExecuteInput struct {
	BatchID      int64
	SnapshotHash string
	Action       string
	Reason       string
}

type PromotionStarReviewBatchPage struct {
	Batch    PromotionStarReviewBatch       `json:"batch"`
	Items    []PromotionStarReviewBatchItem `json:"items"`
	Page     int                            `json:"p"`
	PageSize int                            `json:"page_size"`
	Total    int                            `json:"total"`
}

// ValidatePromotionStarReviewFilters is shared by list and preview. A preview
// never accepts pagination, raw record keys, or a state outside the review queue.
func ValidatePromotionStarReviewFilters(q PromotionStarEventQuery) error {
	if q.UserID < 0 || q.InviteeUserID < 0 || q.RuleID != 0 || q.Record != "" ||
		(q.State != "" && q.State != PromotionStarEventReview && q.State != PromotionStarEventProvisional) ||
		(q.Kind != "" && q.Kind != PromotionStarKindConsumption && q.Kind != PromotionStarKindRefund) ||
		(q.Source != "" && q.Source != PromotionStarSourceWalletUsage && q.Source != PromotionStarSourceSubscriptionBalance) ||
		(q.Reason != "" && !slices.Contains([]string{"reservation_unconfirmed", "realtime", "batch_update", "settlement_unconfirmed", "original_in_review", "unknown"}, q.Reason)) {
		return ErrPromotionStarInvalid
	}
	if _, _, err := promotionStarDayRange(PromotionStarQuery{FromMS: q.FromMS, ToMS: q.ToMS}); err != nil {
		return err
	}
	if (q.FromMS > 0) != (q.ToMS > 0) || q.ToMS > 0 && time.UnixMilli(q.ToMS).After(time.UnixMilli(q.FromMS).AddDate(0, 0, 366)) {
		return ErrPromotionStarInvalid
	}
	return nil
}

func PreviewPromotionStarReviewBatch(identity AuthSessionIdentity, input PromotionStarReviewBatchPreviewInput) (*PromotionStarReviewBatchPage, error) {
	if (input.Action != PromotionStarReviewActionConfirm && input.Action != PromotionStarReviewActionExclude) ||
		strings.TrimSpace(input.Reason) == "" || utf8.RuneCountInString(input.Reason) > 500 ||
		(input.Selection != "ids" && input.Selection != "filter") || ValidatePromotionStarReviewFilters(input.Filters) != nil ||
		input.Filters.Offset != 0 || input.Filters.Limit != 0 {
		return nil, ErrPromotionStarInvalid
	}
	ids := slices.Clone(input.EventIDs)
	if input.Selection == "ids" {
		if len(ids) == 0 || len(ids) > PromotionStarReviewBatchLimit {
			return nil, ErrPromotionStarInvalid
		}
		slices.Sort(ids)
		for i, id := range ids {
			if id <= 0 || i > 0 && id == ids[i-1] {
				return nil, ErrPromotionStarInvalid
			}
		}
	} else if len(ids) != 0 {
		return nil, ErrPromotionStarInvalid
	}
	filters := input.Filters
	filters.UnresolvedOnly = true
	filtersJSON, err := common.Marshal(filters)
	if err != nil {
		return nil, err
	}
	var result *PromotionStarReviewBatchPage
	err = promotionStarTransaction(nil, func(tx *gorm.DB) error {
		if err := validatePromotionStarAdminSessionWithTx(tx, identity); err != nil {
			return err
		}
		scope, err := promotionStarEventScope(filters)
		if err != nil {
			return err
		}
		// The subquery carries exactly the list filters; the outer SELECT uses
		// this transaction and caps only detection, never the approved selection.
		query := tx.Where("id IN (?)", scope.Select("id"))
		if input.Selection == "ids" {
			query = query.Where("id IN ?", ids)
		}
		var events []PromotionStarEvent
		if err := query.Order("id ASC").Limit(PromotionStarReviewBatchLimit + 1).Find(&events).Error; err != nil {
			return err
		}
		if len(events) == 0 || len(events) > PromotionStarReviewBatchLimit || input.Selection == "ids" && len(events) != len(ids) {
			return ErrPromotionStarInvalid
		}
		// Consumption always precedes refunds, even if IDs arrived in a
		// different order. Both execution order and snapshots enter the hash.
		slices.SortStableFunc(events, func(a, b PromotionStarEvent) int {
			if a.Kind != b.Kind {
				if a.Kind == PromotionStarKindConsumption {
					return -1
				}
				return 1
			}
			if a.ID < b.ID {
				return -1
			}
			if a.ID > b.ID {
				return 1
			}
			return 0
		})
		simulatedOriginals := make(map[int64]PromotionStarEvent)
		if input.Action == PromotionStarReviewActionConfirm {
			for _, event := range events {
				if event.Kind == PromotionStarKindConsumption {
					simulatedOriginals[event.ID] = event
				}
			}
			originalIDs := make([]int64, 0)
			seenOriginals := make(map[int64]bool)
			for _, event := range events {
				if event.Kind != PromotionStarKindRefund || seenOriginals[event.OriginalEventID] {
					continue
				}
				seenOriginals[event.OriginalEventID] = true
				if _, selected := simulatedOriginals[event.OriginalEventID]; !selected {
					originalIDs = append(originalIDs, event.OriginalEventID)
				}
			}
			// Load each external dependency once, within this preview transaction.
			// Chunked IN queries also fit older SQLite parameter limits.
			for ids := range slices.Chunk(originalIDs, 500) {
				var originals []PromotionStarEvent
				if err := tx.Where("id IN ?", ids).Find(&originals).Error; err != nil {
					return err
				}
				for _, original := range originals {
					simulatedOriginals[original.ID] = original
				}
			}
		}
		now := time.Now().UnixMilli()
		batch := PromotionStarReviewBatch{
			OwnerID: identity.UserID, SessionID: identity.SessionID, UserAuthVersion: identity.UserAuthVersion, SessionVersion: identity.SessionVersion,
			Selection: input.Selection, FiltersJSON: string(filtersJSON), Action: input.Action, Reason: input.Reason,
			Status: PromotionStarReviewBatchPreview, CreatedAtMS: now, UpdatedAtMS: now, ExpiresAtMS: now + PromotionStarReviewBatchTTL.Milliseconds(),
			Total: len(events), RemainingCount: len(events), ConsumptionQuota: "0", RefundQuota: "0",
		}
		if err := tx.Create(&batch).Error; err != nil {
			return err
		}
		items := make([]PromotionStarReviewBatchItem, 0, len(events))
		consumption, refund := decimal.Zero, decimal.Zero
		for i, event := range events {
			amount, err := promotionStarQuota(event.Quota, false)
			if err != nil {
				return err
			}
			canConfirm := PromotionStarReviewCanConfirm(event.State, event.SettledAtMS, event.ReviewReason) && !strings.Contains(event.InternalEvidence, PromotionStarReviewRealtime)
			ineligibleReason := ""
			if input.Action == PromotionStarReviewActionConfirm {
				switch {
				case !canConfirm:
					ineligibleReason = "unsettled"
					if strings.Contains(event.InternalEvidence, PromotionStarReviewRealtime) || strings.Contains(event.ReviewReason, PromotionStarReviewRealtime) {
						ineligibleReason = "realtime"
					}
				case event.Kind == PromotionStarKindRefund:
					original := simulatedOriginals[event.OriginalEventID]
					refunded, _, err := promotionStarRefundTotal(original, amount, event.SettledAtMS)
					switch {
					case errors.Is(err, ErrPromotionStarOriginalUnsettled):
						ineligibleReason = "original_unsettled"
					case errors.Is(err, ErrPromotionStarRefundExceeded):
						ineligibleReason = "refund_exceeded"
					case errors.Is(err, ErrPromotionStarInvalid):
						ineligibleReason = "not_eligible"
					case err != nil:
						return err
					default:
						// A rejected refund must not spend the remaining capacity.
						original.RefundedQuota = refunded.String()
						simulatedOriginals[original.ID] = original
					}
					canConfirm = err == nil
				default:
					// Model the earlier selected consumption's finalized state in
					// a separate copy, never in the immutable event snapshot.
					original := event
					original.State = PromotionStarEventPending
					if original.RuleID == 0 || amount.IsZero() {
						original.State = PromotionStarEventIgnored
					}
					simulatedOriginals[original.ID] = original
				}
			}
			eligible := input.Action == PromotionStarReviewActionExclude || canConfirm
			item := PromotionStarReviewBatchItem{
				BatchID: batch.ID, Position: i + 1, EventID: event.ID, EventKey: event.EventKey, OriginalEventKey: event.OriginalEventKey, OriginalEventID: event.OriginalEventID,
				UserID: event.PromoterUserID, InviteeUserID: event.UserID, Kind: event.Kind, Source: event.Source, State: event.State, Quota: event.Quota,
				SettledAtMS: event.SettledAtMS, UpdatedAtMS: event.UpdatedAtMS, RuleID: event.RuleID, RateBPS: event.RateBPS,
				ReviewReason: event.ReviewReason, EvidenceHash: promotionStarKeyHash(event.InternalEvidence), CanConfirm: canConfirm, Eligible: eligible,
				IneligibleReason: ineligibleReason, Result: PromotionStarReviewResultPending,
			}
			items = append(items, item)
			if eligible {
				batch.EligibleCount++
			} else {
				batch.IneligibleCount++
			}
			if event.Kind == PromotionStarKindRefund {
				refund = refund.Add(amount)
			} else {
				consumption = consumption.Add(amount)
			}
		}
		batch.ConsumptionQuota, batch.RefundQuota = consumption.String(), refund.String()
		batch.SnapshotHash, err = promotionStarReviewBatchHash(batch, items)
		if err != nil {
			return err
		}
		if err := tx.Model(&batch).Updates(map[string]any{
			"snapshot_hash": batch.SnapshotHash, "eligible_count": batch.EligibleCount, "ineligible_count": batch.IneligibleCount,
			"consumption_quota": batch.ConsumptionQuota, "refund_quota": batch.RefundQuota,
		}).Error; err != nil {
			return err
		}
		// Small inserts remain below SQLite's parameter limit on older drivers.
		if err := tx.CreateInBatches(&items, 20).Error; err != nil {
			return err
		}
		result = &PromotionStarReviewBatchPage{Batch: batch, Items: slices.Clone(items[:min(20, len(items))]), Page: 1, PageSize: 20, Total: len(items)}
		return nil
	})
	return result, err
}

// promotionStarReviewBatchHash intentionally ignores checkpoint fields. It binds
// every event snapshot (including a hash of private evidence) and execution order.
func promotionStarReviewBatchHash(batch PromotionStarReviewBatch, items []PromotionStarReviewBatchItem) (string, error) {
	type snapshot struct {
		Position         int
		EventID          int64
		EventKey         string
		OriginalEventKey string
		OriginalEventID  int64
		UserID           int
		InviteeUserID    int
		Kind             string
		Source           string
		State            string
		Quota            string
		SettledAtMS      int64
		UpdatedAtMS      int64
		RuleID           int64
		RateBPS          int
		ReviewReason     string
		EvidenceHash     string
		CanConfirm       bool
		Eligible         bool
		IneligibleReason string
	}
	frozen := make([]snapshot, 0, len(items))
	for _, item := range items {
		frozen = append(frozen, snapshot{
			Position: item.Position, EventID: item.EventID, EventKey: item.EventKey, OriginalEventKey: item.OriginalEventKey, OriginalEventID: item.OriginalEventID,
			UserID: item.UserID, InviteeUserID: item.InviteeUserID, Kind: item.Kind, Source: item.Source, State: item.State, Quota: item.Quota,
			SettledAtMS: item.SettledAtMS, UpdatedAtMS: item.UpdatedAtMS, RuleID: item.RuleID, RateBPS: item.RateBPS,
			ReviewReason: item.ReviewReason, EvidenceHash: item.EvidenceHash, CanConfirm: item.CanConfirm, Eligible: item.Eligible, IneligibleReason: item.IneligibleReason,
		})
	}
	payload, err := common.Marshal(struct {
		Version          int
		BatchID          int64
		OwnerID          int
		SessionID        string
		UserAuthVersion  int64
		SessionVersion   int64
		Selection        string
		FiltersJSON      string
		Action           string
		Reason           string
		CreatedAtMS      int64
		ExpiresAtMS      int64
		Total            int
		EligibleCount    int
		IneligibleCount  int
		ConsumptionQuota string
		RefundQuota      string
		Items            []snapshot
	}{
		Version: 1, BatchID: batch.ID, OwnerID: batch.OwnerID, SessionID: batch.SessionID,
		UserAuthVersion: batch.UserAuthVersion, SessionVersion: batch.SessionVersion, Selection: batch.Selection, FiltersJSON: batch.FiltersJSON,
		Action: batch.Action, Reason: batch.Reason, CreatedAtMS: batch.CreatedAtMS, ExpiresAtMS: batch.ExpiresAtMS,
		Total: batch.Total, EligibleCount: batch.EligibleCount, IneligibleCount: batch.IneligibleCount,
		ConsumptionQuota: batch.ConsumptionQuota, RefundQuota: batch.RefundQuota, Items: frozen,
	})
	if err != nil {
		return "", err
	}
	return promotionStarKeyHash(string(payload)), nil
}

func promotionStarReviewBatchOwner(batch PromotionStarReviewBatch, identity AuthSessionIdentity) bool {
	return batch.OwnerID == identity.UserID && batch.SessionID == identity.SessionID &&
		batch.UserAuthVersion == identity.UserAuthVersion && batch.SessionVersion == identity.SessionVersion
}

func GetPromotionStarReviewBatch(identity AuthSessionIdentity, batchID int64, page, pageSize int) (*PromotionStarReviewBatchPage, error) {
	if batchID <= 0 || page <= 0 || page > 1000000 || pageSize <= 0 || pageSize > 100 {
		return nil, ErrPromotionStarInvalid
	}
	result := &PromotionStarReviewBatchPage{Items: []PromotionStarReviewBatchItem{}, Page: page, PageSize: pageSize}
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := validatePromotionStarAdminSessionWithTx(tx, identity); err != nil {
			return err
		}
		if err := lockForUpdate(tx).First(&result.Batch, batchID).Error; err != nil {
			return err
		}
		if !promotionStarReviewBatchOwner(result.Batch, identity) {
			return ErrPromotionStarBatchAccessDenied
		}
		result.Total = result.Batch.Total
		if result.Batch.Status == PromotionStarReviewBatchRunning && result.Batch.RunExpiresAtMS <= time.Now().UnixMilli() {
			result.Batch.Status = PromotionStarReviewBatchPaused
		}
		return tx.Where("batch_id = ?", batchID).Order("position ASC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&result.Items).Error
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// ExecutePromotionStarReviewBatch consumes one already-verified authorization for
// the entire immutable batch. A new invocation always needs a fresh proof; it
// fences an interrupted older invocation and only visits pending checkpoints.
func ExecutePromotionStarReviewBatch(ctx context.Context, authorization *AuthFlowAuthorization, input PromotionStarReviewBatchExecuteInput) (*PromotionStarReviewBatchPage, error) {
	if authorization == nil || input.BatchID <= 0 {
		return nil, ErrPromotionStarInvalid
	}
	var items []PromotionStarReviewBatchItem
	err := promotionStarTransaction(nil, func(tx *gorm.DB) error {
		if err := validatePromotionStarAdminAuthorizationWithTx(tx, authorization, "admin.promotion_star.review_batch"); err != nil {
			return err
		}
		var batch PromotionStarReviewBatch
		if err := lockForUpdate(tx).First(&batch, input.BatchID).Error; err != nil {
			return err
		}
		if !promotionStarReviewBatchOwner(batch, authorization.AuthSessionIdentity) {
			return ErrPromotionStarForbidden
		}
		if batch.SnapshotHash != input.SnapshotHash || batch.Action != input.Action || batch.Reason != input.Reason || batch.Total <= 0 || batch.Total > PromotionStarReviewBatchLimit {
			return ErrPromotionStarConflict
		}
		if batch.AuthorizedAtMS == 0 && batch.ExpiresAtMS <= time.Now().UnixMilli() {
			return ErrPromotionStarReviewBatchExpired
		}
		items = nil
		if err := tx.Where("batch_id = ?", batch.ID).Order("position ASC").Find(&items).Error; err != nil {
			return err
		}
		hash, err := promotionStarReviewBatchHash(batch, items)
		if err != nil {
			return err
		}
		if len(items) != batch.Total || hash != batch.SnapshotHash {
			return ErrPromotionStarConflict
		}
		var proof AuthFlow
		if err := tx.First(&proof, authorization.ProofID).Error; err != nil {
			return err
		}
		now := time.Now().UnixMilli()
		status := PromotionStarReviewBatchRunning
		if batch.RemainingCount == 0 {
			status = PromotionStarReviewBatchCompleted
		}
		authorizedAt := batch.AuthorizedAtMS
		if authorizedAt == 0 {
			authorizedAt = now
		}
		return tx.Model(&batch).Updates(map[string]any{
			"status": status, "authorized_at_ms": authorizedAt, "active_proof_id": authorization.ProofID,
			"run_expires_at_ms": proof.ExpiresAt.UnixMilli(), "updated_at_ms": now,
		}).Error
	})
	if err != nil {
		return nil, err
	}
	var runErr error
	for _, item := range items {
		if item.Result != PromotionStarReviewResultPending {
			continue
		}
		if err := ctx.Err(); err != nil {
			runErr = err
			break
		}
		if err := applyPromotionStarReviewBatchItem(authorization, input.BatchID, item.ID); err != nil {
			runErr = err
			break
		}
	}
	// Use a fresh DB context so a disconnected client cannot roll back the last
	// committed item or prevent the remaining work from being resumable.
	pauseErr := DB.Model(&PromotionStarReviewBatch{}).
		Where("id = ? AND active_proof_id = ? AND status = ?", input.BatchID, authorization.ProofID, PromotionStarReviewBatchRunning).
		Updates(map[string]any{"status": PromotionStarReviewBatchPaused, "updated_at_ms": time.Now().UnixMilli()}).Error
	result, readErr := GetPromotionStarReviewBatch(authorization.AuthSessionIdentity, input.BatchID, 1, 20)
	return result, errors.Join(runErr, pauseErr, readErr)
}

func applyPromotionStarReviewBatchItem(authorization *AuthFlowAuthorization, batchID, itemID int64) error {
	return promotionStarTransaction(nil, func(tx *gorm.DB) error {
		if err := validatePromotionStarAdminSessionWithTx(tx, authorization.AuthSessionIdentity); err != nil {
			return err
		}
		var batch PromotionStarReviewBatch
		if err := lockForUpdate(tx).First(&batch, batchID).Error; err != nil {
			return err
		}
		if !promotionStarReviewBatchOwner(batch, authorization.AuthSessionIdentity) || batch.ActiveProofID != authorization.ProofID || batch.Status != PromotionStarReviewBatchRunning {
			return ErrPromotionStarConflict
		}
		if batch.RunExpiresAtMS <= time.Now().UnixMilli() {
			return ErrAuthFlowExpired
		}
		var item PromotionStarReviewBatchItem
		if err := lockForUpdate(tx).Where("id = ? AND batch_id = ?", itemID, batchID).First(&item).Error; err != nil {
			return err
		}
		if item.Result != PromotionStarReviewResultPending {
			return nil
		}
		result, code, state := PromotionStarReviewResultSuccess, "applied", ""
		var event PromotionStarEvent
		err := lockForUpdate(tx).First(&event, item.EventID).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			result, code = PromotionStarReviewResultSkip, "event_missing"
		case err != nil:
			return err
		default:
			state = event.State
			if event.EventKey != item.EventKey || event.OriginalEventKey != item.OriginalEventKey || event.OriginalEventID != item.OriginalEventID ||
				event.PromoterUserID != item.UserID || event.UserID != item.InviteeUserID || event.Kind != item.Kind || event.Source != item.Source ||
				event.State != item.State || event.UpdatedAtMS != item.UpdatedAtMS || event.Quota != item.Quota || event.SettledAtMS != item.SettledAtMS ||
				event.RuleID != item.RuleID || event.RateBPS != item.RateBPS || event.ReviewReason != item.ReviewReason || promotionStarKeyHash(event.InternalEvidence) != item.EvidenceHash {
				result, code = PromotionStarReviewResultSkip, "snapshot_changed"
			} else if !item.Eligible {
				result, code = PromotionStarReviewResultSkip, item.IneligibleReason
			} else {
				targetState := PromotionStarEventPending
				if batch.Action == PromotionStarReviewActionExclude {
					targetState = PromotionStarEventIgnored
				}
				// Shared control SQL bypasses prepared statements for MySQL while
				// preserving rollback errors that must abort this entire item.
				savepoint := "ps_review_" + common.GetUUID()
				if err := promotionStarFundingControl(tx, "SAVEPOINT "+savepoint); err != nil {
					return err
				}
				resolved, applyErr := applyPromotionStarReviewWithTx(tx, authorization.UserID, PromotionStarReviewInput{
					EventID: item.EventID, EventKey: item.EventKey, State: targetState, Reason: batch.Reason, ExpectedState: item.State,
					ExpectedUpdatedAtMS: item.UpdatedAtMS, ExpectedQuota: item.Quota, ExpectedSettledAtMS: item.SettledAtMS,
				})
				if applyErr != nil {
					if rollbackErr := promotionStarFundingControl(tx, "ROLLBACK TO SAVEPOINT "+savepoint); rollbackErr != nil {
						return errors.Join(applyErr, rollbackErr)
					}
				}
				if releaseErr := promotionStarFundingControl(tx, "RELEASE SAVEPOINT "+savepoint); releaseErr != nil {
					return errors.Join(applyErr, releaseErr)
				}
				err = applyErr
				if err == nil {
					state = resolved.State
				}
				switch {
				case errors.Is(err, ErrPromotionStarConflict), errors.Is(err, gorm.ErrRecordNotFound):
					result, code = PromotionStarReviewResultSkip, "snapshot_changed"
				case errors.Is(err, ErrPromotionStarOriginalUnsettled):
					result, code = PromotionStarReviewResultFail, "original_unsettled"
				case errors.Is(err, ErrPromotionStarRefundExceeded):
					result, code = PromotionStarReviewResultFail, "refund_exceeded"
				case errors.Is(err, ErrPromotionStarInvalid):
					result, code = PromotionStarReviewResultFail, "not_eligible"
				case err != nil:
					// Operational/SQL errors stop the run and leave this item
					// pending. They cannot become a misleading completed result.
					return err
				}
			}
		}
		now := time.Now().UnixMilli()
		if err := tx.Model(&item).Updates(map[string]any{
			"result": result, "result_code": code, "result_state": state, "processed_at_ms": now,
		}).Error; err != nil {
			return err
		}
		batch.ProcessedCount++
		batch.RemainingCount--
		switch result {
		case PromotionStarReviewResultSuccess:
			batch.SuccessCount++
		case PromotionStarReviewResultSkip:
			batch.SkipCount++
		case PromotionStarReviewResultFail:
			batch.FailCount++
		}
		if batch.RemainingCount == 0 {
			batch.Status = PromotionStarReviewBatchCompleted
		}
		if batch.RemainingCount < 0 || batch.ProcessedCount > batch.Total {
			return fmt.Errorf("%w: invalid batch checkpoint", ErrPromotionStarConflict)
		}
		return tx.Model(&batch).Updates(map[string]any{
			"processed_count": batch.ProcessedCount, "remaining_count": batch.RemainingCount, "success_count": batch.SuccessCount,
			"skip_count": batch.SkipCount, "fail_count": batch.FailCount, "status": batch.Status, "updated_at_ms": now,
		}).Error
	})
}

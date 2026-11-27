package model

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// PromotionStarAutoPolicy is independent of promotion eligibility and pricing.
// A missing row is version zero, disabled. Every authorized update advances the
// version, so disabling and re-enabling never opts old events back into review.
// This model is only exposed by administrator endpoints, not promoter views.
type PromotionStarAutoPolicy struct {
	UserID        int    `json:"user_id" gorm:"primaryKey;autoIncrement:false"`
	Enabled       bool   `json:"enabled" gorm:"not null"`
	Version       int64  `json:"version" gorm:"not null"`
	EffectiveAtMS int64  `json:"effective_at_ms" gorm:"not null"`
	OperatorID    int    `json:"operator_id" gorm:"not null"`
	Reason        string `json:"reason" gorm:"type:text;not null"`
	UpdatedAtMS   int64  `json:"updated_at_ms" gorm:"not null"`
}

type PromotionStarAutoPolicyChange struct {
	ID            int64  `json:"-" gorm:"primaryKey"`
	UserID        int    `json:"-" gorm:"not null;uniqueIndex:,composite:policy_version,priority:1"`
	Version       int64  `json:"-" gorm:"not null;uniqueIndex:,composite:policy_version,priority:2"`
	Enabled       bool   `json:"-" gorm:"not null"`
	EffectiveAtMS int64  `json:"-" gorm:"not null"`
	OperatorID    int    `json:"-" gorm:"not null"`
	Reason        string `json:"-" gorm:"type:text;not null"`
	CreatedAtMS   int64  `json:"-" gorm:"not null"`
}

type PromotionStarAutoPolicyInput struct {
	UserID          int
	Enabled         bool
	ExpectedVersion int64
	Reason          string
}

func GetPromotionStarAutoPolicy(userID int) (*PromotionStarAutoPolicy, error) {
	if userID <= 0 {
		return nil, ErrPromotionStarInvalid
	}
	policy := PromotionStarAutoPolicy{UserID: userID}
	err := DB.Where("user_id = ?", userID).First(&policy).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &policy, nil
	}
	return &policy, err
}

func ListPromotionStarAutoPolicies(userIDs []int) (map[int]PromotionStarAutoPolicy, error) {
	policies := make(map[int]PromotionStarAutoPolicy, len(userIDs))
	for _, userID := range userIDs {
		if userID <= 0 {
			return nil, ErrPromotionStarInvalid
		}
		policies[userID] = PromotionStarAutoPolicy{UserID: userID}
	}
	if len(userIDs) == 0 {
		return policies, nil
	}
	var rows []PromotionStarAutoPolicy
	if err := DB.Where("user_id IN ?", userIDs).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, policy := range rows {
		policies[policy.UserID] = policy
	}
	return policies, nil
}

// SetPromotionStarAutoPolicyForAdmin consumes a fresh, session-bound privileged
// authorization in the same transaction as the expected-version check and audit.
// It neither grants the PROMOTER flag nor changes any wallet or historical event.
func SetPromotionStarAutoPolicyForAdmin(authorization *AuthFlowAuthorization, input PromotionStarAutoPolicyInput) (*PromotionStarAutoPolicy, error) {
	if input.UserID <= 0 || input.ExpectedVersion < 0 || input.ExpectedVersion == math.MaxInt64 ||
		strings.TrimSpace(input.Reason) == "" || len(input.Reason) > 2000 {
		return nil, ErrPromotionStarInvalid
	}
	var policy PromotionStarAutoPolicy
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := validatePromotionStarAdminAuthorizationWithTx(tx, authorization, "admin.promotion_star.auto_review"); err != nil {
			return err
		}
		// The user lock serializes first-policy creation with event capture too.
		var user User
		if err := lockForUpdate(tx).Select("id", "status").First(&user, input.UserID).Error; err != nil {
			return err
		}
		var profile PromotionStarProfile
		if err := lockForUpdate(tx).Where("user_id = ?", input.UserID).First(&profile).Error; err != nil {
			return err
		}
		if input.Enabled && (profile.Status != PromotionStarStatusActive || user.Status != common.UserStatusEnabled) {
			return ErrPromotionStarForbidden
		}
		policy = PromotionStarAutoPolicy{UserID: input.UserID}
		err := lockForUpdate(tx).Where("user_id = ?", input.UserID).First(&policy).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if policy.Version != input.ExpectedVersion {
			return ErrPromotionStarConflict
		}
		now := time.Now().UnixMilli()
		policy.Enabled, policy.Version = input.Enabled, policy.Version+1
		policy.EffectiveAtMS, policy.UpdatedAtMS = now, now
		policy.OperatorID, policy.Reason = authorization.UserID, input.Reason
		if err := tx.Save(&policy).Error; err != nil {
			return err
		}
		return tx.Create(&PromotionStarAutoPolicyChange{
			UserID: policy.UserID, Version: policy.Version, Enabled: policy.Enabled,
			EffectiveAtMS: now, OperatorID: policy.OperatorID, Reason: policy.Reason, CreatedAtMS: now,
		}).Error
	})
	if err != nil {
		return nil, err
	}
	return &policy, nil
}

func (*PromotionStarAutoPolicyChange) BeforeUpdate(*gorm.DB) error {
	return ErrPromotionStarLedgerImmutable
}
func (*PromotionStarAutoPolicyChange) BeforeDelete(*gorm.DB) error {
	return ErrPromotionStarLedgerImmutable
}

var promotionStarAutoReviewScan struct {
	sync.Mutex
	db      *gorm.DB
	afterID int64
}

// ProcessPromotionStarAutoReviews only releases a frozen review fact to the
// existing ledger worker. Wallet operations are never performed or replayed in
// this retryable accounting transaction. Uncertain evidence remains manual.
func ProcessPromotionStarAutoReviews(limit int) error {
	if limit <= 0 || limit > 10000 {
		return ErrPromotionStarInvalid
	}
	// A bounded keyset scan advances past incomplete and old-policy reviews.
	// Always taking the first N IDs would starve later committed events forever.
	promotionStarAutoReviewScan.Lock()
	if promotionStarAutoReviewScan.db != DB {
		promotionStarAutoReviewScan.db, promotionStarAutoReviewScan.afterID = DB, 0
	}
	var ids []int64
	query := DB.Model(&PromotionStarEvent{}).
		Where("state = ? AND finalized_state = ? AND auto_review_policy_version > 0 AND settled_at_ms > 0 AND funding_invalid_at_ms = 0", PromotionStarEventReview, PromotionStarEventReview)
	err := query.Session(&gorm.Session{}).Where("id > ?", promotionStarAutoReviewScan.afterID).Order("id ASC").Limit(limit).Pluck("id", &ids).Error
	if err == nil && len(ids) == 0 && promotionStarAutoReviewScan.afterID != 0 {
		err = query.Order("id ASC").Limit(limit).Pluck("id", &ids).Error
	}
	if err == nil {
		promotionStarAutoReviewScan.afterID = 0
		if len(ids) > 0 {
			promotionStarAutoReviewScan.afterID = ids[len(ids)-1]
		}
	}
	promotionStarAutoReviewScan.Unlock()
	if err != nil {
		return err
	}
	for _, id := range ids {
		err := promotionStarTransaction(nil, func(tx *gorm.DB) error {
			var event PromotionStarEvent
			if err := lockForUpdate(tx).First(&event, id).Error; err != nil {
				return err
			}
			if event.State != PromotionStarEventReview || event.FinalizedState != PromotionStarEventReview ||
				event.AutoReviewPolicyVersion <= 0 || event.AutoReviewedAtMS != 0 || event.FundingInvalidAtMS != 0 ||
				event.SettledAtMS <= 0 || event.Source != PromotionStarSourceWalletUsage ||
				strings.Contains(event.ReviewReason, PromotionStarReviewRealtime) || strings.Contains(event.InternalEvidence, PromotionStarReviewRealtime) {
				return nil
			}
			quota, err := promotionStarQuota(event.Quota, false)
			if err != nil || !quota.IsPositive() || event.UserID <= 0 || event.UserID == event.PromoterUserID {
				return nil
			}
			var user User
			err = lockForUpdate(tx).Select("id", "status").First(&user, event.PromoterUserID).Error
			if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && user.Status != common.UserStatusEnabled {
				return nil
			}
			if err != nil {
				return err
			}
			var profile PromotionStarProfile
			err = lockForUpdate(tx).Where("user_id = ?", event.PromoterUserID).First(&profile).Error
			if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && profile.Status != PromotionStarStatusActive {
				return nil
			}
			if err != nil {
				return err
			}
			var policy PromotionStarAutoPolicy
			err = lockForUpdate(tx).Where("user_id = ?", event.PromoterUserID).First(&policy).Error
			if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && (!policy.Enabled || policy.Version != event.AutoReviewPolicyVersion) {
				return nil
			}
			if err != nil {
				return err
			}
			if event.Kind == PromotionStarKindRefund {
				var original PromotionStarEvent
				if err := lockForUpdate(tx).First(&original, event.OriginalEventID).Error; err != nil {
					if errors.Is(err, gorm.ErrRecordNotFound) {
						return nil
					}
					return err
				}
				if original.EventKey != event.OriginalEventKey || original.Kind != PromotionStarKindConsumption ||
					original.UserID != event.UserID || original.PromoterUserID != event.PromoterUserID || original.Source != event.Source ||
					(original.State != PromotionStarEventPending && original.State != PromotionStarEventProcessed && original.State != PromotionStarEventIgnored) ||
					original.SettledAtMS <= 0 || original.SettledAtMS > event.SettledAtMS {
					return nil
				}
				// Refund eligibility is inherited by the existing finalizer, never
				// re-priced using a new promotion rule.
				if original.RuleID == 0 || original.RateBPS < 0 || original.RateBPS > 10000 {
					return nil
				}
			} else if event.Kind == PromotionStarKindConsumption {
				if event.RuleID == 0 || event.RateBPS < 0 || event.RateBPS > 10000 {
					return nil
				}
				var rule PromotionStarRule
				err := tx.First(&rule, event.RuleID).Error
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return nil
				}
				if err != nil {
					return err
				}
				if rule.UserID != event.PromoterUserID || rule.Status != PromotionStarStatusActive || rule.RateBPS != event.RateBPS || rule.EffectiveAtMS > event.SettledAtMS {
					return nil
				}
			} else {
				return nil
			}
			complete, err := promotionStarCommittedFunding(tx, &event, quota)
			if err != nil || !complete {
				return err
			}
			evidence := event.InternalEvidence + fmt.Sprintf("\nSYSTEM confirmed committed wallet receipts under auto-review policy version %d", policy.Version)
			if len(evidence) > 8000 {
				return nil
			}
			if err := promotionStarFinalize(tx, &event, PromotionStarFinalizeInput{
				Quota: event.Quota, SettledAtMS: event.SettledAtMS, State: PromotionStarEventPending, InternalEvidence: evidence,
			}); err != nil {
				return err
			}
			return tx.Model(&PromotionStarEvent{}).Where("id = ?", event.ID).Updates(map[string]any{
				"auto_reviewed_at_ms": time.Now().UnixMilli(), "auto_reviewed_policy_version": policy.Version, "auto_review_actor": "SYSTEM",
			}).Error
		})
		// Conflicting frozen facts and over-refunds are left for manual review;
		// the transaction rolls back rather than partially advancing a refund.
		if err != nil && !errors.Is(err, ErrPromotionStarConflict) && !errors.Is(err, ErrPromotionStarInvalid) &&
			!errors.Is(err, ErrPromotionStarRefundExceeded) && !errors.Is(err, ErrPromotionStarOriginalUnsettled) {
			return err
		}
	}
	return nil
}

// promotionStarCommittedFunding validates a sealed, caller-owned manifest, not a
// manifest reconstructed from whichever intents happened to survive a crash.
func promotionStarCommittedFunding(tx *gorm.DB, event *PromotionStarEvent, quota decimal.Decimal) (bool, error) {
	phases := []string{PromotionStarFundingCharge}
	switch event.FundingCaptureMode {
	case PromotionStarFundingCharge:
		if event.Kind != PromotionStarKindConsumption {
			return false, nil
		}
	case PromotionStarFundingReservation:
		if event.Kind != PromotionStarKindConsumption {
			return false, nil
		}
		phases = []string{PromotionStarFundingReservation, PromotionStarFundingCompletion}
	case PromotionStarFundingRefund:
		if event.Kind != PromotionStarKindRefund {
			return false, nil
		}
		phases = []string{PromotionStarFundingRefund}
	default:
		return false, nil
	}
	var captures []PromotionStarFundingCapture
	if err := lockForUpdate(tx).Where("event_id = ?", event.ID).Find(&captures).Error; err != nil {
		return false, err
	}
	if len(captures) != len(phases) {
		return false, nil
	}
	byPhase := make(map[string]PromotionStarFundingCapture, len(captures))
	for _, capture := range captures {
		if capture.Invalid || !capture.Successful || capture.SealedAtMS == 0 || capture.StartedAtMS < event.CreatedAtMS || capture.UserID != event.UserID {
			return false, nil
		}
		if _, duplicate := byPhase[capture.Phase]; duplicate {
			return false, nil
		}
		byPhase[capture.Phase] = capture
	}
	total := decimal.Zero
	for _, phase := range phases {
		capture, exists := byPhase[phase]
		if !exists {
			return false, nil
		}
		complete, net, err := promotionStarCaptureReceipts(tx, &capture)
		if err != nil || !complete {
			return false, err
		}
		finalQuota, err := promotionStarQuota(capture.FinalQuota, false)
		if err != nil {
			return false, nil
		}
		if phase == PromotionStarFundingReservation {
			if !net.Equal(finalQuota.Neg()) {
				return false, nil
			}
		} else if !finalQuota.Equal(quota) {
			return false, nil
		}
		total = total.Add(net)
	}
	expected := quota.Neg()
	if event.Kind == PromotionStarKindRefund {
		expected = quota
	}
	return total.Equal(expected), nil
}

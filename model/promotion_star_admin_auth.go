package model

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

var ErrPromotionStarForbidden = errors.New("promotion star action is not permitted")

// validatePromotionStarAdminSessionWithTx keeps browser-session ownership and
// current administrator authority live across preview, polling and every item.
func validatePromotionStarAdminSessionWithTx(tx *gorm.DB, identity AuthSessionIdentity) error {
	if _, pat := ParseAccessTokenSessionID(identity.SessionID); pat {
		return ErrPromotionStarForbidden
	}
	if err := ValidateAuthSessionWithTx(tx, identity); err != nil {
		return err
	}
	var actor User
	if err := tx.Select("id", "role", "status").First(&actor, identity.UserID).Error; err != nil {
		return err
	}
	if actor.Role < common.RoleAdminUser || actor.Status != common.UserStatusEnabled {
		return ErrPromotionStarForbidden
	}
	return nil
}

// validatePromotionStarAdminAuthorizationWithTx rechecks the administrator and
// the consumed, session-bound proof under the same locks as the requested change.
// A bearer PAT cannot become a browser session by supplying a proof.
func validatePromotionStarAdminAuthorizationWithTx(tx *gorm.DB, authorization *AuthFlowAuthorization, scope string) error {
	if authorization == nil || authorization.ProofID <= 0 || authorization.Scope != scope || authorization.ContextHash == "" {
		return ErrAuthFlowInvalid
	}
	if err := validatePromotionStarAdminSessionWithTx(tx, authorization.AuthSessionIdentity); err != nil {
		return err
	}
	var proof AuthFlow
	if err := lockForUpdate(tx).First(&proof, authorization.ProofID).Error; err != nil {
		return err
	}
	if proof.Purpose != AuthFlowPurposeSecurityProof || proof.UserId != authorization.UserID ||
		proof.SessionId != authorization.SessionID || proof.ConsumedAt == nil || proof.Payload != "" {
		return ErrAuthFlowInvalid
	}
	if !proof.ExpiresAt.After(time.Now()) {
		return ErrAuthFlowExpired
	}
	// Mark application in this transaction as well as consumption in the proof
	// framework. An internal retry must not apply the same authorization twice.
	return tx.Model(&proof).Update("payload", "promotion_star_action_applied").Error
}

// SetPromotionStarProfileForAdmin applies a manually authorized lifecycle
// change. No caller-selected operator or effective timestamp is trusted.
func SetPromotionStarProfileForAdmin(authorization *AuthFlowAuthorization, action string, input PromotionStarProfileInput) (*PromotionStarProfile, error) {
	if action != "grant" && action != "rate" && action != "suspend" {
		return nil, ErrPromotionStarInvalid
	}
	var profile *PromotionStarProfile
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := validatePromotionStarAdminAuthorizationWithTx(tx, authorization, "admin.promotion_star."+action); err != nil {
			return err
		}
		if input.UserID <= 0 {
			return ErrPromotionStarInvalid
		}
		var target User
		if err := lockForUpdate(tx).Select("id", "status").First(&target, input.UserID).Error; err != nil {
			return err
		}
		var current PromotionStarProfile
		err := lockForUpdate(tx).Where("user_id = ?", input.UserID).First(&current).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		active := err == nil && current.Status == PromotionStarStatusActive
		if action == "grant" && active || action != "grant" && !active {
			return ErrPromotionStarConflict
		}
		if action != "suspend" && target.Status != common.UserStatusEnabled {
			return ErrPromotionStarForbidden
		}
		input.Status = PromotionStarStatusActive
		if action == "suspend" {
			input.Status, input.RateBPS = PromotionStarStatusSuspended, current.RateBPS
		}
		input.OperatorID, input.EffectiveAtMS = authorization.UserID, time.Now().UnixMilli()
		profile, err = SetPromotionStarProfileWithTx(tx, input)
		if err != nil {
			return err
		}
		if action != "rate" {
			_, err = IncrementUserAuthVersionWithTx(tx, input.UserID)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if action != "rate" {
		// Auth-version fencing invalidates every old access and refresh session,
		// including the current one when an administrator changes their own flag.
		if err := PublishUserAuthCache(input.UserID); err != nil {
			return nil, err
		}
	}
	return profile, nil
}

func AdjustPromotionStarCommissionForAdmin(authorization *AuthFlowAuthorization, input PromotionStarAdjustmentInput) (*PromotionStarLedgerEntry, error) {
	var entry *PromotionStarLedgerEntry
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := validatePromotionStarAdminAuthorizationWithTx(tx, authorization, "admin.promotion_star.adjust"); err != nil {
			return err
		}
		input.OperatorID, input.OccurredAtMS = authorization.UserID, time.Now().UnixMilli()
		var err error
		entry, err = AdjustPromotionStarCommissionWithTx(tx, input)
		return err
	})
	return entry, err
}

// PromotionStarReviewCanConfirm distinguishes a final amount awaiting funding
// reconciliation from an intent or a known unreliable realtime debit total.
func PromotionStarReviewCanConfirm(state string, settledAtMS int64, reviewReason string) bool {
	return state == PromotionStarEventReview && settledAtMS > 0 &&
		!strings.Contains(reviewReason, PromotionStarReviewRealtime)
}

type PromotionStarReviewInput struct {
	EventID             int64
	EventKey            string
	State               string
	Reason              string
	ExpectedState       string
	ExpectedUpdatedAtMS int64
	ExpectedQuota       string
	ExpectedSettledAtMS int64
}

// ResolvePromotionStarReviewForAdmin changes reconciliation state only; the
// recorded consumption and settlement instant are never editable through review.
func ResolvePromotionStarReviewForAdmin(authorization *AuthFlowAuthorization, input PromotionStarReviewInput) error {
	if input.State != PromotionStarEventPending && input.State != PromotionStarEventIgnored {
		return ErrPromotionStarInvalid
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := validatePromotionStarAdminAuthorizationWithTx(tx, authorization, "admin.promotion_star.review"); err != nil {
			return err
		}
		_, err := applyPromotionStarReviewWithTx(tx, authorization.UserID, input)
		return err
	})
}

// applyPromotionStarReviewWithTx is the shared state transition, not a proof
// consumer. A single review consumes its own proof; a batch authorizes once and
// checkpoints this transition with its item under a separate transaction.
func applyPromotionStarReviewWithTx(tx *gorm.DB, operatorID int, input PromotionStarReviewInput) (*PromotionStarEvent, error) {
	if input.State != PromotionStarEventPending && input.State != PromotionStarEventIgnored {
		return nil, ErrPromotionStarInvalid
	}
	var event PromotionStarEvent
	if err := lockForUpdate(tx).First(&event, input.EventID).Error; err != nil {
		return nil, err
	}
	if event.EventKey != input.EventKey || event.State != PromotionStarEventReview && event.State != PromotionStarEventProvisional ||
		input.ExpectedState != "" && event.State != input.ExpectedState ||
		event.UpdatedAtMS != input.ExpectedUpdatedAtMS || event.Quota != input.ExpectedQuota || event.SettledAtMS != input.ExpectedSettledAtMS {
		return nil, ErrPromotionStarConflict
	}
	if input.State == PromotionStarEventPending && (!PromotionStarReviewCanConfirm(event.State, event.SettledAtMS, event.ReviewReason) ||
		strings.Contains(event.InternalEvidence, PromotionStarReviewRealtime)) {
		return nil, ErrPromotionStarInvalid
	}
	evidence := event.InternalEvidence + fmt.Sprintf(promotionStarResolutionFormat, operatorID, input.State, input.Reason)
	if err := promotionStarFinalize(tx, &event, PromotionStarFinalizeInput{
		Quota: event.Quota, SettledAtMS: event.SettledAtMS, State: input.State, InternalEvidence: evidence,
	}); err != nil {
		return nil, err
	}
	return &event, nil
}

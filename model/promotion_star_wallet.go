package model

import (
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const (
	PromotionStarFundingCharge      = "charge"
	PromotionStarFundingReservation = "reservation"
	PromotionStarFundingCompletion  = "completion"
	PromotionStarFundingRefund      = "refund"

	// Aliases keep phase names explicit at host call sites.
	PromotionStarFundingPhaseCharge      = PromotionStarFundingCharge
	PromotionStarFundingPhaseReservation = PromotionStarFundingReservation
	PromotionStarFundingPhaseCompletion  = PromotionStarFundingCompletion
	PromotionStarFundingPhaseRefund      = PromotionStarFundingRefund
)

// A capture starts before its host funding segment. Only the live owner may
// freeze its complete manifest. Restarting a process cannot seal a partial set
// of intents reconstructed from the database.
type PromotionStarFundingCapture struct {
	ID             int64  `json:"-" gorm:"primaryKey"`
	PhaseKeyHash   string `json:"-" gorm:"type:char(64);not null;uniqueIndex"`
	EventID        int64  `json:"-" gorm:"not null;index"`
	UserID         int    `json:"-" gorm:"not null"`
	Phase          string `json:"-" gorm:"type:varchar(16);not null"`
	Manifest       string `json:"-" gorm:"type:text;not null"`
	OperationCount int    `json:"-" gorm:"not null"`
	FinalQuota     string `json:"-" gorm:"type:text;not null"`
	Successful     bool   `json:"-" gorm:"not null"`
	Invalid        bool   `json:"-" gorm:"not null"`
	InvalidReason  string `json:"-" gorm:"type:text;not null"`
	StartedAtMS    int64  `json:"-" gorm:"not null"`
	SealedAtMS     int64  `json:"-" gorm:"not null"`
}

// Intents are committed before their wallet operations. A receipt is separate:
// it exists only if that exact operation's SQL wallet mutation committed.
type PromotionStarWalletIntent struct {
	OperationID string `json:"-" gorm:"type:char(36);primaryKey"`
	CaptureID   int64  `json:"-" gorm:"not null;index"`
	EventID     int64  `json:"-" gorm:"not null;index"`
	UserID      int    `json:"-" gorm:"not null"`
	Phase       string `json:"-" gorm:"type:varchar(16);not null"`
	Delta       string `json:"-" gorm:"type:text;not null"`
	CreatedAtMS int64  `json:"-" gorm:"not null"`
}

type PromotionStarWalletReceipt struct {
	OperationID   string `json:"-" gorm:"type:char(36);primaryKey"`
	CaptureID     int64  `json:"-" gorm:"not null;index"`
	EventID       int64  `json:"-" gorm:"not null;index"`
	UserID        int    `json:"-" gorm:"not null"`
	Phase         string `json:"-" gorm:"type:varchar(16);not null"`
	Delta         string `json:"-" gorm:"type:text;not null"`
	CommittedAtMS int64  `json:"-" gorm:"not null"`
}

type promotionStarWalletManifestOperation struct {
	OperationID string `json:"operation_id"`
	Delta       string `json:"delta"`
}

// PromotionStarFundingTrace is a host-owned, best-effort evidence collector.
// Neither its failures nor receipt failures authorize retrying a wallet mutation.
// A nil trace preserves the legacy wallet path and is safe to Seal/Invalidate.
type PromotionStarFundingTrace struct {
	mu         sync.Mutex
	db         *gorm.DB
	eventID    int64
	captureID  int64
	userID     int
	phase      string
	manifest   []promotionStarWalletManifestOperation
	invalid    atomic.Bool
	sealed     bool
	finalQuota int
	successful bool
}

type promotionStarWalletOperation struct {
	intent     PromotionStarWalletIntent
	trace      *PromotionStarFundingTrace
	registered bool
}

// NewPromotionStarFundingTrace returns nil for historical/untracked events. A
// failure looking up or starting a tracked segment returns an incomplete trace,
// never a successful empty manifest. No wallet statement runs in this function.
func NewPromotionStarFundingTrace(eventKey string, userID int, phase string) *PromotionStarFundingTrace {
	trace := &PromotionStarFundingTrace{db: DB, userID: userID, phase: phase}
	if DB == nil {
		trace.invalid.Store(true)
		return trace
	}
	var tracked bool
	err := DB.Transaction(func(tx *gorm.DB) error {
		var event PromotionStarEvent
		if err := lockForUpdate(tx).Where("key_hash = ?", promotionStarKeyHash(eventKey)).First(&event).Error; err != nil {
			return err
		}
		if event.EventKey != eventKey {
			return ErrPromotionStarConflict
		}
		if event.AutoReviewPolicyVersion == 0 || event.Source != PromotionStarSourceWalletUsage {
			return nil
		}
		tracked, trace.eventID = true, event.ID
		if userID <= 0 || event.UserID != userID || event.FundingInvalidAtMS != 0 ||
			(event.State != PromotionStarEventProvisional && event.State != PromotionStarEventReview) {
			return ErrPromotionStarConflict
		}
		switch phase {
		case PromotionStarFundingCharge, PromotionStarFundingReservation:
			if event.Kind != PromotionStarKindConsumption || event.FundingCaptureMode != "" && event.FundingCaptureMode != phase {
				return ErrPromotionStarConflict
			}
		case PromotionStarFundingCompletion:
			if event.Kind != PromotionStarKindConsumption || event.FundingCaptureMode != PromotionStarFundingReservation {
				return ErrPromotionStarConflict
			}
			var reservation PromotionStarFundingCapture
			if err := lockForUpdate(tx).Where("phase_key_hash = ?", promotionStarKeyHash(event.EventKey+"|"+PromotionStarFundingReservation)).First(&reservation).Error; err != nil {
				return err
			}
			if reservation.EventID != event.ID || reservation.UserID != userID || reservation.Invalid || !reservation.Successful || reservation.SealedAtMS == 0 {
				return ErrPromotionStarConflict
			}
		case PromotionStarFundingRefund:
			if event.Kind != PromotionStarKindRefund || event.FundingCaptureMode != "" && event.FundingCaptureMode != phase {
				return ErrPromotionStarConflict
			}
		default:
			return ErrPromotionStarInvalid
		}
		capture := PromotionStarFundingCapture{
			PhaseKeyHash: promotionStarKeyHash(event.EventKey + "|" + phase), EventID: event.ID, UserID: userID, Phase: phase,
			Manifest: "[]", FinalQuota: "0", StartedAtMS: time.Now().UnixMilli(),
		}
		if err := tx.Create(&capture).Error; err != nil {
			return err
		}
		trace.captureID = capture.ID
		if event.FundingCaptureMode == "" {
			return tx.Model(&PromotionStarEvent{}).Where("id = ?", event.ID).Update("funding_capture_mode", phase).Error
		}
		return nil
	})
	if !tracked && (err == nil || errors.Is(err, gorm.ErrRecordNotFound)) {
		return nil
	}
	if err != nil {
		trace.invalid.Store(true)
		_ = trace.persistInvalid("Funding segment could not be started")
		promotionStarFundingError(err)
	}
	return trace
}

func promotionStarFundingError(err error) {
	if err != nil {
		common.SysError(common.LogText("promotion star wallet evidence capture failed: %s", err.Error()))
	}
}

// Invalidate is sticky and best-effort. Callers log/ignore returned errors rather
// than changing an accepted task's debit/refund contract or retrying its wallet.
func (trace *PromotionStarFundingTrace) Invalidate(reason string) error {
	if trace == nil {
		return nil
	}
	trace.mu.Lock()
	defer trace.mu.Unlock()
	trace.invalid.Store(true)
	err := trace.persistInvalid(reason)
	promotionStarFundingError(err)
	return err
}

func (trace *PromotionStarFundingTrace) persistInvalid(reason string) error {
	if trace.db == nil || trace.db != DB || trace.eventID == 0 {
		return nil
	}
	if len(reason) > 2000 {
		reason = "Funding evidence is incomplete"
	}
	return trace.db.Transaction(func(tx *gorm.DB) error {
		return promotionStarInvalidateFundingWithTx(tx, trace.eventID, trace.captureID, reason)
	})
}

func promotionStarInvalidateFundingWithTx(tx *gorm.DB, eventID, captureID int64, reason string) error {
	if err := tx.Model(&PromotionStarEvent{}).Where("id = ?", eventID).Update("funding_invalid_at_ms", time.Now().UnixMilli()).Error; err != nil {
		return err
	}
	query := tx.Model(&PromotionStarFundingCapture{}).Where("event_id = ?", eventID)
	if captureID > 0 {
		query = query.Where("id = ?", captureID)
	}
	return query.Updates(map[string]any{"invalid": true, "invalid_reason": reason, "successful": false}).Error
}

// Seal freezes the live collector's full operation manifest only after the host
// funding segment has completed. finalQuota for completion is the total final
// task consumption, not merely its delta. Reservation and completion are sealed
// independently; reservation alone can never prove a completed task's funding.
func (trace *PromotionStarFundingTrace) Seal(finalQuota int, successful bool) error {
	if trace == nil {
		return nil
	}
	trace.mu.Lock()
	defer trace.mu.Unlock()
	if trace.sealed && !trace.invalid.Load() && trace.finalQuota == finalQuota && trace.successful == successful {
		return nil
	}
	if trace.invalid.Load() || trace.sealed || !successful || finalQuota < 0 || common.ValidateWalletQuota(finalQuota) != nil || trace.captureID == 0 || trace.db != DB {
		trace.invalid.Store(true)
		err := trace.persistInvalid("Funding segment did not complete reliably")
		if err == nil {
			err = ErrPromotionStarConflict
		}
		promotionStarFundingError(err)
		return err
	}
	manifest, err := common.Marshal(trace.manifest)
	if err == nil {
		err = trace.db.Transaction(func(tx *gorm.DB) error {
			var event PromotionStarEvent
			if err := lockForUpdate(tx).First(&event, trace.eventID).Error; err != nil {
				return err
			}
			var capture PromotionStarFundingCapture
			if err := lockForUpdate(tx).First(&capture, trace.captureID).Error; err != nil {
				return err
			}
			if event.FundingInvalidAtMS != 0 || capture.Invalid || capture.SealedAtMS != 0 || capture.EventID != event.ID || capture.UserID != trace.userID || capture.Phase != trace.phase {
				return ErrPromotionStarConflict
			}
			var intents []PromotionStarWalletIntent
			if err := tx.Where("capture_id = ?", capture.ID).Find(&intents).Error; err != nil {
				return err
			}
			if len(intents) != len(trace.manifest) {
				return ErrPromotionStarConflict
			}
			byID := make(map[string]PromotionStarWalletIntent, len(intents))
			for _, intent := range intents {
				byID[intent.OperationID] = intent
			}
			for _, operation := range trace.manifest {
				intent, ok := byID[operation.OperationID]
				if !ok || intent.Delta != operation.Delta || intent.EventID != event.ID || intent.UserID != trace.userID || intent.Phase != trace.phase {
					return ErrPromotionStarConflict
				}
			}
			return tx.Model(&PromotionStarFundingCapture{}).Where("id = ?", capture.ID).Updates(map[string]any{
				"manifest": string(manifest), "operation_count": len(trace.manifest), "final_quota": strconv.Itoa(finalQuota),
				"successful": true, "sealed_at_ms": time.Now().UnixMilli(),
			}).Error
		})
	}
	if err != nil {
		trace.invalid.Store(true)
		_ = trace.persistInvalid("Funding manifest could not be sealed")
		promotionStarFundingError(err)
		return err
	}
	trace.sealed, trace.finalQuota, trace.successful = true, finalQuota, successful
	return nil
}

// promotionStarBeginWalletOperation registers the intent BEFORE Redis or SQL
// mutation. Registration failure only disables evidence, never the host action.
// Multiple traces cannot claim the same physical wallet mutation for two events.
func promotionStarBeginWalletOperation(userID, delta int, traces []*PromotionStarFundingTrace) *promotionStarWalletOperation {
	var trace *PromotionStarFundingTrace
	for _, candidate := range traces {
		if candidate == nil {
			continue
		}
		if trace != nil {
			for _, invalid := range traces {
				_ = invalid.Invalidate("A wallet operation had multiple funding owners")
			}
			return nil
		}
		trace = candidate
	}
	if trace == nil {
		return nil
	}
	trace.mu.Lock()
	defer trace.mu.Unlock()
	operation := &promotionStarWalletOperation{trace: trace}
	if trace.invalid.Load() || trace.sealed || trace.userID != userID || trace.captureID == 0 || trace.db != DB {
		trace.invalid.Store(true)
		_ = trace.persistInvalid("Wallet operation was outside its live funding segment")
		return operation
	}
	intent := PromotionStarWalletIntent{
		OperationID: uuid.NewString(), CaptureID: trace.captureID, EventID: trace.eventID, UserID: userID,
		Phase: trace.phase, Delta: strconv.Itoa(delta), CreatedAtMS: time.Now().UnixMilli(),
	}
	trace.manifest = append(trace.manifest, promotionStarWalletManifestOperation{OperationID: intent.OperationID, Delta: intent.Delta})
	operation.intent = intent
	err := trace.db.Transaction(func(tx *gorm.DB) error {
		var event PromotionStarEvent
		if err := lockForUpdate(tx).First(&event, trace.eventID).Error; err != nil {
			return err
		}
		var capture PromotionStarFundingCapture
		if err := lockForUpdate(tx).First(&capture, trace.captureID).Error; err != nil {
			return err
		}
		if event.FundingInvalidAtMS != 0 || capture.Invalid || capture.SealedAtMS != 0 || capture.UserID != userID || capture.EventID != trace.eventID || capture.Phase != trace.phase {
			return ErrPromotionStarConflict
		}
		return tx.Create(&intent).Error
	})
	if err != nil {
		trace.invalid.Store(true)
		_ = trace.persistInvalid("Wallet operation intent could not be registered")
		promotionStarFundingError(err)
		return operation
	}
	operation.registered = true
	return operation
}

func promotionStarInvalidateWalletOperations(operations []*promotionStarWalletOperation, reason string) {
	for _, operation := range operations {
		if operation != nil {
			_ = operation.trace.Invalidate(reason)
		}
	}
}

// promotionStarWalletTransaction executes its wallet callback exactly once. A
// savepoint confines receipt failure (including PostgreSQL aborted statements)
// to evidence; no receipt is accepted unless the outer wallet commit succeeds.
func promotionStarWalletTransaction(operations []*promotionStarWalletOperation, mutation func(*gorm.DB) (bool, error)) (bool, error) {
	if len(operations) == 0 || len(operations) == 1 && operations[0] == nil {
		return mutation(DB)
	}
	var applied bool
	err := DB.Transaction(func(tx *gorm.DB) error {
		var err error
		applied, err = mutation(tx)
		if err != nil || !applied {
			return err
		}
		return promotionStarPersistWalletReceipts(tx, operations)
	})
	if err != nil || !applied {
		promotionStarInvalidateWalletOperations(operations, "Wallet mutation did not commit")
	}
	return applied && err == nil, err
}

func promotionStarFundingControl(tx *gorm.DB, statement string) error {
	// Session with Context clones Statement before ConnPool is changed. MySQL
	// cannot prepare SAVEPOINT; unwrap only this control statement, not wallet
	// SQL or receipt inserts. A caller passes only server-generated identifiers.
	control := tx.Session(&gorm.Session{NewDB: true, Context: tx.Statement.Context})
	if prepared, ok := control.Statement.ConnPool.(*gorm.PreparedStmtTX); ok {
		control.Statement.ConnPool = prepared.Tx
	}
	return control.Exec(statement).Error
}

func promotionStarPersistWalletReceipts(tx *gorm.DB, operations []*promotionStarWalletOperation) error {
	// Validate the entire immutable queue snapshot before inserting any receipt.
	// A repeated operation represents two host deltas, not an idempotent retry.
	// In particular, do not let the first receipt survive a later duplicate while
	// an invalid-marker write is unavailable.
	seen := make(map[string]bool, len(operations))
	var registered []*promotionStarWalletOperation
	conflicted := false
	for _, operation := range operations {
		if operation == nil || !operation.registered {
			continue
		}
		if seen[operation.intent.OperationID] {
			conflicted = true
		}
		seen[operation.intent.OperationID] = true
		registered = append(registered, operation)
	}
	if len(registered) == 0 {
		return nil
	}
	// GORM's nested Transaction mutates the receiver's Error on SAVEPOINT
	// failure and does not return ROLLBACK TO failures. Use isolated sessions
	// and explicit savepoints so evidence errors cannot poison a successful
	// host commit or leave partial receipts behind unnoticed.
	savepoint := "ps_receipts_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	savepointErr := promotionStarFundingControl(tx, "SAVEPOINT "+savepoint)
	if savepointErr != nil {
		promotionStarFundingError(savepointErr)
		return promotionStarMarkReceiptFailure(tx, registered)
	}
	err := func() error {
		receiptTx := tx.Session(&gorm.Session{NewDB: true})
		if conflicted {
			return ErrPromotionStarConflict
		}
		for _, operation := range registered {
			intent := operation.intent
			var stored PromotionStarWalletIntent
			if err := receiptTx.Where("operation_id = ?", intent.OperationID).First(&stored).Error; err != nil {
				return err
			}
			if stored != intent {
				return ErrPromotionStarConflict
			}
			// One savepoint covers the complete snapshot: a conflict on any
			// receipt rolls back all receipts newly inserted for this mutation.
			if err := receiptTx.Create(&PromotionStarWalletReceipt{
				OperationID: intent.OperationID, CaptureID: intent.CaptureID, EventID: intent.EventID,
				UserID: intent.UserID, Phase: intent.Phase, Delta: intent.Delta, CommittedAtMS: time.Now().UnixMilli(),
			}).Error; err != nil {
				return err
			}
		}
		return nil
	}()
	if err == nil {
		return nil
	}
	promotionStarFundingError(err)
	if rollbackErr := promotionStarFundingControl(tx, "ROLLBACK TO SAVEPOINT "+savepoint); rollbackErr != nil {
		// Without a successful rollback partial receipts cannot be trusted.
		// Abort the outer transaction rather than commit a wallet mutation with
		// potentially false proof. The callback is never replayed here.
		return rollbackErr
	}
	return promotionStarMarkReceiptFailure(tx, registered)
}

func promotionStarMarkReceiptFailure(tx *gorm.DB, operations []*promotionStarWalletOperation) error {
	for _, operation := range operations {
		operation.trace.invalid.Store(true)
		intent := operation.intent
		// These sessions own their Error, not the host transaction's Error.
		// Execute savepoint SQL directly: pinned PostgreSQL/SQLite dialects do
		// not propagate Exec failures from their SavePoint/RollbackTo methods.
		savepoint := "ps_invalid_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		if err := promotionStarFundingControl(tx, "SAVEPOINT "+savepoint); err != nil {
			promotionStarFundingError(err)
			continue
		}
		invalidateErr := promotionStarInvalidateFundingWithTx(tx.Session(&gorm.Session{NewDB: true}), intent.EventID, intent.CaptureID, "Committed wallet receipt is missing or conflicted")
		if invalidateErr == nil {
			continue
		}
		promotionStarFundingError(invalidateErr)
		if rollbackErr := promotionStarFundingControl(tx, "ROLLBACK TO SAVEPOINT "+savepoint); rollbackErr != nil {
			return rollbackErr
		}
	}
	return nil
}

func promotionStarCaptureReceipts(tx *gorm.DB, capture *PromotionStarFundingCapture) (bool, decimal.Decimal, error) {
	var manifest []promotionStarWalletManifestOperation
	if err := common.UnmarshalJsonStr(capture.Manifest, &manifest); err != nil || len(manifest) != capture.OperationCount {
		return false, decimal.Zero, nil
	}
	var intents []PromotionStarWalletIntent
	if err := tx.Where("capture_id = ?", capture.ID).Find(&intents).Error; err != nil {
		return false, decimal.Zero, err
	}
	var receipts []PromotionStarWalletReceipt
	if err := tx.Where("capture_id = ?", capture.ID).Find(&receipts).Error; err != nil {
		return false, decimal.Zero, err
	}
	if len(intents) != len(manifest) || len(receipts) != len(manifest) {
		return false, decimal.Zero, nil
	}
	byIntent := make(map[string]PromotionStarWalletIntent, len(intents))
	for _, intent := range intents {
		byIntent[intent.OperationID] = intent
	}
	byReceipt := make(map[string]PromotionStarWalletReceipt, len(receipts))
	for _, receipt := range receipts {
		byReceipt[receipt.OperationID] = receipt
	}
	seen := make(map[string]bool, len(manifest))
	total := decimal.Zero
	for _, operation := range manifest {
		intent, foundIntent := byIntent[operation.OperationID]
		receipt, foundReceipt := byReceipt[operation.OperationID]
		if seen[operation.OperationID] || !foundIntent || !foundReceipt || intent.OperationID == "" ||
			intent.CaptureID != capture.ID || intent.EventID != capture.EventID || intent.UserID != capture.UserID || intent.Phase != capture.Phase ||
			receipt.CaptureID != capture.ID || receipt.EventID != capture.EventID || receipt.UserID != capture.UserID || receipt.Phase != capture.Phase ||
			intent.Delta != operation.Delta || receipt.Delta != operation.Delta || receipt.CommittedAtMS <= 0 ||
			intent.CreatedAtMS < capture.StartedAtMS || intent.CreatedAtMS > capture.SealedAtMS {
			return false, decimal.Zero, nil
		}
		seen[operation.OperationID] = true
		if strings.Contains(operation.Delta, ".") {
			return false, decimal.Zero, nil
		}
		delta, err := promotionStarQuota(operation.Delta, true)
		if err != nil {
			return false, decimal.Zero, nil
		}
		total = total.Add(delta)
	}
	return true, total, nil
}

func (*PromotionStarWalletIntent) BeforeUpdate(*gorm.DB) error {
	return ErrPromotionStarLedgerImmutable
}
func (*PromotionStarWalletIntent) BeforeDelete(*gorm.DB) error {
	return ErrPromotionStarLedgerImmutable
}
func (*PromotionStarWalletReceipt) BeforeUpdate(*gorm.DB) error {
	return ErrPromotionStarLedgerImmutable
}
func (*PromotionStarWalletReceipt) BeforeDelete(*gorm.DB) error {
	return ErrPromotionStarLedgerImmutable
}

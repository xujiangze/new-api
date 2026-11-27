package service

import (
	"errors"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"gorm.io/gorm"
)

func promotionRelayEventKey(info *relaycommon.RelayInfo) string {
	if info.TaskRelayInfo != nil && info.PublicTaskID != "" {
		return "task:" + info.PublicTaskID
	}
	if info.RequestId == "" {
		info.RequestId = common.NewRequestId()
	}
	return "request:" + info.RequestId
}

// Capture before funding so a crash cannot silently turn an uncertain debit
// into a confirmed commission. Processing these records never moves funds.
func beginPromotionWalletConsumption(userID int, key string) error {
	if !model.PromotionStarReady() {
		return nil
	}
	_, err := model.RecordPromotionStarEvent(nil, model.PromotionStarEventInput{
		EventKey: key,
		UserID:   userID,
		Kind:     model.PromotionStarKindConsumption,
		Source:   model.PromotionStarSourceWalletUsage,
		Quota:    "0",
		State:    model.PromotionStarEventProvisional,
	})
	return err
}

func finishPromotionWalletConsumption(key string, quota int, fundingApplied bool) {
	if !model.PromotionStarReady() {
		return
	}
	event, err := model.GetPromotionStarEvent(key)
	if errors.Is(err, gorm.ErrRecordNotFound) || event == nil && err == nil {
		return
	}
	if err != nil {
		common.SysError(common.LogText("promotion consumption lookup failed: %s", err.Error()))
		return
	}
	if event.State == model.PromotionStarEventPending || event.State == model.PromotionStarEventProcessed || event.State == model.PromotionStarEventIgnored {
		return
	}
	state, evidence := model.PromotionStarEventPending, ""
	if !fundingApplied {
		state, evidence = model.PromotionStarEventReview, model.PromotionStarEvidenceSettlementUnconfirmed
	} else if common.BatchUpdateEnabled {
		state, evidence = model.PromotionStarEventReview, model.PromotionStarEvidenceBatchUpdate
	}
	if quota == 0 && fundingApplied && !common.BatchUpdateEnabled {
		state = model.PromotionStarEventIgnored
	}
	settledAtMS := time.Now().UnixMilli()
	if event.State == model.PromotionStarEventReview && event.SettledAtMS > 0 {
		settledAtMS = event.SettledAtMS
	}
	finalization := model.PromotionStarFinalizeInput{
		Quota: strconv.Itoa(max(quota, 0)), SettledAtMS: settledAtMS,
		State: state, InternalEvidence: evidence,
	}
	_, err = model.FinalizePromotionStarEvent(nil, key, finalization)
	if errors.Is(err, model.ErrPromotionStarOriginalUnsettled) && event.Kind == model.PromotionStarKindRefund {
		finalization.State = model.PromotionStarEventReview
		finalization.InternalEvidence = model.PromotionStarEvidenceOriginalInReview
		_, err = model.FinalizePromotionStarEvent(nil, key, finalization)
	}
	if err != nil {
		common.SysError(common.LogText("promotion consumption finalization failed: %s", err.Error()))
	}
}

func recordPromotionRelaySettlement(info *relaycommon.RelayInfo, quota int, fundingApplied bool, trace *model.PromotionStarFundingTrace) {
	if !model.PromotionStarReady() || info == nil || info.IsChannelTest || info.BillingSource == BillingSourceSubscription {
		return
	}
	key := promotionRelayEventKey(info)
	if info.RelayFormat == types.RelayFormatOpenAIRealtime {
		trace.Invalidate(model.PromotionStarReviewRealtime)
		trace.Seal(quota, false)
		// The host separately debits response events and its closing summary.
		// Keep one unresolved fact rather than paying commission on both paths.
		if _, err := model.FinalizePromotionStarEvent(nil, key, model.PromotionStarFinalizeInput{
			Quota: strconv.Itoa(max(quota, 0)), SettledAtMS: time.Now().UnixMilli(),
			State: model.PromotionStarEventReview, InternalEvidence: model.PromotionStarReviewRealtime,
		}); err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			common.SysError(common.LogText("promotion realtime reconciliation recording failed: %s", err.Error()))
		}
		return
	}
	// Seal the complete host funding algorithm, including no-delta settlements.
	// Token quota adjustments are not proof of a wallet debit.
	if err := trace.Seal(quota, fundingApplied); err != nil {
		fundingApplied = false
	}
	if info.TaskRelayInfo != nil && info.PublicTaskID != "" {
		if err := model.RecordPromotionStarReservation(nil, key, strconv.Itoa(max(quota, 0)), fundingApplied && !common.BatchUpdateEnabled); err != nil {
			common.SysError(common.LogText("promotion task reservation recording failed: %s", err.Error()))
		}
		return
	}
	finishPromotionWalletConsumption(key, quota, fundingApplied)
}

// beginPromotionTaskCompletion must run before the terminal funding algorithm.
// Reconstructing it later from a terminal task row would hide a crash between
// the status CAS and its non-idempotent wallet adjustment.
func beginPromotionTaskCompletion(task *model.Task) *model.PromotionStarFundingTrace {
	if task == nil || !model.PromotionStarReady() || task.PrivateData.BillingSource == BillingSourceSubscription {
		return nil
	}
	if task.Status != model.TaskStatusSuccess && task.Status != model.TaskStatusFailure {
		return nil
	}
	key := "task:" + task.TaskID
	event, err := model.GetPromotionStarEvent(key)
	if err == nil && event.SettledAtMS > 0 {
		return nil
	}
	return model.NewPromotionStarFundingTrace(key, task.UserId, model.PromotionStarFundingCompletion)
}

// RecordPromotionStarTaskCompletion records terminal facts. Only callers that
// witnessed the complete terminal funding algorithm may supply its trace.
func RecordPromotionStarTaskCompletion(task *model.Task, traces ...*model.PromotionStarFundingTrace) {
	if task == nil || !model.PromotionStarReady() || task.PrivateData.BillingSource == BillingSourceSubscription {
		return
	}
	if task.Status != model.TaskStatusSuccess && task.Status != model.TaskStatusFailure {
		return
	}
	terminalFundingCaptured := false
	for _, trace := range traces {
		if trace != nil {
			terminalFundingCaptured = trace.Seal(task.Quota, true) == nil
		}
	}
	key := "task:" + task.TaskID
	event, err := model.GetPromotionStarEvent(key)
	if errors.Is(err, gorm.ErrRecordNotFound) || event == nil && err == nil {
		return
	}
	if err != nil {
		common.SysError(common.LogText("promotion task lookup failed: %s", err.Error()))
		return
	}
	if event.State != model.PromotionStarEventProvisional && (event.State != model.PromotionStarEventReview || event.SettledAtMS > 0) {
		return
	}
	fundingApplied := event.ReservationConfirmed && event.State == model.PromotionStarEventProvisional
	if event.AutoReviewPolicyVersion > 0 && !terminalFundingCaptured {
		fundingApplied = false
	}
	finishPromotionWalletConsumption(key, task.Quota, fundingApplied)
}

// RecordPromotionStarImmediateTaskCompletion binds an inline terminal result to
// this request's actual wallet barrier, never to its task status alone.
func RecordPromotionStarImmediateTaskCompletion(info *relaycommon.RelayInfo, task *model.Task) {
	if info == nil || task == nil || info.IsChannelTest || info.BillingSource == BillingSourceSubscription ||
		info.RelayFormat == types.RelayFormatOpenAIRealtime || task.TaskID == "" ||
		(task.Status != model.TaskStatusSuccess && task.Status != model.TaskStatusFailure) {
		return
	}
	session, ok := info.Billing.(*BillingSession)
	if !ok {
		RecordPromotionStarTaskCompletion(task)
		return
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	funding, ok := session.funding.(*WalletFunding)
	if !ok || !session.fundingSettled || session.fundingQuota != task.Quota ||
		session.relayInfo.UserId != task.UserId || promotionRelayEventKey(session.relayInfo) != "task:"+task.TaskID {
		RecordPromotionStarTaskCompletion(task)
		return
	}
	if funding.trace == nil {
		RecordPromotionStarTaskCompletion(task)
		return
	}
	trace := beginPromotionTaskCompletion(task)
	RecordPromotionStarTaskCompletion(task, trace)
}

func beginPromotionWalletRefund(key string, userID int, quota int) (string, error) {
	if !model.PromotionStarReady() || quota <= 0 {
		return "", nil
	}
	original, err := model.GetPromotionStarEvent(key)
	if errors.Is(err, gorm.ErrRecordNotFound) || original == nil && err == nil {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	finalizedIgnored := original.State == model.PromotionStarEventIgnored && original.AutoReviewPolicyVersion > 0 && original.SettledAtMS > 0
	if original.State != model.PromotionStarEventPending && original.State != model.PromotionStarEventProcessed && !finalizedIgnored &&
		(original.State != model.PromotionStarEventReview || original.AutoReviewPolicyVersion > 0 && original.SettledAtMS == 0) {
		return "", nil
	}
	refundKey := key + ":refund"
	_, err = model.RecordPromotionStarEvent(nil, model.PromotionStarEventInput{
		EventKey:         refundKey,
		Kind:             model.PromotionStarKindRefund,
		Source:           model.PromotionStarSourceWalletUsage,
		UserID:           userID,
		Quota:            strconv.Itoa(quota),
		OriginalEventKey: key,
		State:            model.PromotionStarEventProvisional,
	})
	return refundKey, err
}

func finishPromotionWalletRefund(originalKey, refundKey string, quota int, fundingApplied bool) {
	if refundKey != "" {
		finishPromotionWalletConsumption(refundKey, quota, fundingApplied)
		return
	}
	if fundingApplied {
		finishPromotionWalletConsumption(originalKey, 0, true)
	} else {
		finishPromotionWalletConsumption(originalKey, quota, false)
	}
}

// Legacy Midjourney has its own charging path, but shares the promotion ledger.
func RecordPromotionStarMidjourneyCompletion(task *model.Midjourney) {
	if task == nil || task.Status != "SUCCESS" || !model.PromotionStarReady() {
		return
	}
	key := "midjourney:" + strconv.Itoa(task.Id)
	event, err := model.GetPromotionStarEvent(key)
	if errors.Is(err, gorm.ErrRecordNotFound) || event == nil && err == nil {
		return
	}
	if err != nil {
		common.SysError(common.LogText("promotion Midjourney lookup failed: %s", err.Error()))
		return
	}
	if event.State == model.PromotionStarEventProvisional || event.State == model.PromotionStarEventReview && event.SettledAtMS == 0 {
		// Legacy Midjourney has a fixed reservation and no success-time wallet
		// adjustment. Its explicit success callback completes that empty phase;
		// the independently sealed reservation must still prove the full debit.
		trace := model.NewPromotionStarFundingTrace(key, task.UserId, model.PromotionStarFundingCompletion)
		fundingApplied := event.ReservationConfirmed && event.State == model.PromotionStarEventProvisional
		if err := trace.Seal(task.Quota, true); err != nil {
			fundingApplied = false
		}
		finishPromotionWalletConsumption(key, task.Quota, fundingApplied)
	}
}

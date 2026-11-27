package model

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// Settlement hooks record these texts as private evidence. Reconciliation
// reads map them to reason codes instead of exposing the texts.
const (
	PromotionStarEvidenceSettlementUnconfirmed = "Wallet settlement was not confirmed"
	PromotionStarEvidenceBatchUpdate           = "Wallet batch updates require reconciliation"
	PromotionStarEvidenceOriginalInReview      = "Original consumption requires reconciliation before its refund"
	PromotionStarReviewReservation             = "Wallet reservation requires reconciliation"

	promotionStarResolutionMarker = "\nAdministrator "
	promotionStarResolutionFormat = promotionStarResolutionMarker + "%d resolved review as %s: %s"
)

var promotionStarRecordPrefixes = []string{"request", "task", "midjourney", "subscription"}

type PromotionStarUserName struct {
	Username    string
	DisplayName string
}

// PromotionStarReconciliationEvent is one administrator-only reconciliation
// detail. Empty usernames mean the user no longer exists.
type PromotionStarReconciliationEvent struct {
	ID                        int64  `json:"id"`
	Kind                      string `json:"kind"`
	Source                    string `json:"source"`
	State                     string `json:"state"`
	Reason                    string `json:"reason"`
	RecordType                string `json:"record_type"`
	RecordID                  string `json:"record_id"`
	AdditionalFee             bool   `json:"additional_fee"`
	OriginalEventID           int64  `json:"original_event_id"`
	PromoterUserID            int    `json:"promoter_user_id"`
	PromoterUsername          string `json:"promoter_username"`
	PromoterDisplayName       string `json:"promoter_display_name"`
	PromoterHasProfile        bool   `json:"promoter_has_profile"`
	InviteeUserID             int    `json:"invitee_user_id"`
	InviteeUsername           string `json:"invitee_username"`
	InviteeDisplayName        string `json:"invitee_display_name"`
	Quota                     string `json:"quota"`
	CommissionQuota           string `json:"commission_quota"`
	RuleID                    int64  `json:"rule_id"`
	RateBPS                   int    `json:"rate_bps"`
	SettledAtMS               int64  `json:"settled_at_ms"`
	CreatedAtMS               int64  `json:"created_at_ms"`
	ProcessedAtMS             int64  `json:"processed_at_ms"`
	ResolvedBy                int    `json:"resolved_by"`
	ResolvedByUsername        string `json:"resolved_by_username"`
	ResolutionReason          string `json:"resolution_reason"`
	ReviewActor               string `json:"review_actor"`
	AutoReviewedAtMS          int64  `json:"auto_reviewed_at_ms"`
	AutoReviewedPolicyVersion int64  `json:"auto_reviewed_policy_version"`
}

type PromotionStarAdjustmentRecord struct {
	ID                  int64  `json:"id"`
	Day                 string `json:"day"`
	OccurredAtMS        int64  `json:"occurred_at_ms"`
	CommissionQuota     string `json:"commission_quota"`
	PublicReason        string `json:"public_reason"`
	InternalEvidence    string `json:"internal_evidence"`
	OperatorID          int    `json:"operator_id"`
	OperatorUsername    string `json:"operator_username"`
	OperatorDisplayName string `json:"operator_display_name"`
}

// PromotionStarReconciliation pairs totals recomputed from individual events
// and adjustments with the daily aggregates for the same calendar days.
type PromotionStarReconciliation struct {
	Details PromotionStarSummary
	Summary PromotionStarSummary
	Counts  map[string]int64
	Stable  bool
}

func GetPromotionStarUserNames(ids []int) (map[int]PromotionStarUserName, error) {
	unique := slices.Clone(ids)
	slices.Sort(unique)
	unique = slices.DeleteFunc(slices.Compact(unique), func(id int) bool { return id <= 0 })
	names := make(map[int]PromotionStarUserName, len(unique))
	if len(unique) == 0 {
		return names, nil
	}
	var users []User
	if err := DB.Select("id", "username", "display_name").Where("id IN ?", unique).Find(&users).Error; err != nil {
		return nil, err
	}
	for _, user := range users {
		names[user.Id] = PromotionStarUserName{Username: user.Username, DisplayName: user.DisplayName}
	}
	return names, nil
}

func promotionStarEventScope(q PromotionStarEventQuery) (*gorm.DB, error) {
	if q.Offset < 0 || q.Limit < 0 || q.Limit > 200 || q.UserID < 0 || q.InviteeUserID < 0 || q.RuleID < 0 || len(q.Record) > 128 ||
		q.FromMS < 0 || q.ToMS < 0 || (q.FromMS > 0) != (q.ToMS > 0) || (q.ToMS > 0 && q.FromMS >= q.ToMS) {
		return nil, ErrPromotionStarInvalid
	}
	query := DB.Model(&PromotionStarEvent{})
	if q.UnresolvedOnly {
		query = query.Where("state IN ?", []string{PromotionStarEventProvisional, PromotionStarEventReview})
	}
	if q.State != "" {
		query = query.Where("state = ?", q.State)
	}
	if q.Source != "" {
		query = query.Where("source = ?", q.Source)
	}
	if q.Kind != "" {
		query = query.Where("kind = ?", q.Kind)
	}
	if q.UserID > 0 {
		query = query.Where("promoter_user_id = ?", q.UserID)
	}
	if q.InviteeUserID > 0 {
		query = query.Where("user_id = ?", q.InviteeUserID)
	}
	if q.RuleID > 0 {
		query = query.Where("rule_id = ?", q.RuleID)
	}
	if q.Reason != "" {
		// These fixed evidence texts are written by the gateway. Filter only
		// unresolved states, before administrator explanations can be appended.
		query = query.Where("state IN ?", []string{PromotionStarEventReview, PromotionStarEventProvisional})
		switch q.Reason {
		case "reservation_unconfirmed":
			query = query.Where("review_reason = ?", PromotionStarReviewReservation)
		case "realtime":
			query = query.Where("review_reason = ?", PromotionStarReviewRealtime)
		case "batch_update":
			query = query.Where("internal_evidence = ?", PromotionStarEvidenceBatchUpdate)
		case "settlement_unconfirmed":
			query = query.Where("internal_evidence = ?", PromotionStarEvidenceSettlementUnconfirmed)
		case "original_in_review":
			query = query.Where("internal_evidence = ?", PromotionStarEvidenceOriginalInReview)
		case "unknown":
			query = query.Where("review_reason NOT IN ? AND internal_evidence NOT IN ?",
				[]string{PromotionStarReviewReservation, PromotionStarReviewRealtime},
				[]string{PromotionStarEvidenceBatchUpdate, PromotionStarEvidenceSettlementUnconfirmed, PromotionStarEvidenceOriginalInReview, PromotionStarReviewRealtime})
		default:
			return nil, ErrPromotionStarInvalid
		}
	}
	if q.ToMS > 0 {
		// Unsettled events have no settlement instant; their creation time
		// places them in the range. Both branches use the promoter index.
		query = query.Where("((settled_at_ms >= ? AND settled_at_ms < ?) OR (settled_at_ms = 0 AND created_at_ms >= ? AND created_at_ms < ?))",
			q.FromMS, q.ToMS, q.FromMS, q.ToMS)
	}
	if q.Record != "" {
		keys, err := promotionStarRecordKeys(q.Record)
		if err != nil {
			return nil, err
		}
		hashes := make([]string, 0, len(keys))
		for _, key := range keys {
			hashes = append(hashes, promotionStarKeyHash(key))
		}
		query = query.Where("key_hash IN ? AND event_key IN ?", hashes, keys)
	}
	return query, nil
}

// promotionStarRecordKeys expands an original record ID to the event keys of
// its consumption and refund. Drawing IDs resolve through their task rows.
func promotionStarRecordKeys(record string) ([]string, error) {
	var keys []string
	prefix, id, prefixed := strings.Cut(record, ":")
	prefixed = prefixed && slices.Contains(promotionStarRecordPrefixes, prefix)
	if prefixed && prefix != "midjourney" {
		keys = append(keys, record)
	} else if !prefixed {
		for _, prefix := range []string{"request", "task", "subscription"} {
			keys = append(keys, prefix+":"+record)
		}
	}
	if !prefixed || prefix == "midjourney" {
		drawingID := record
		if prefixed {
			drawingID = id
		}
		var ids []int
		if err := DB.Model(&Midjourney{}).Where("mj_id = ?", drawingID).Pluck("id", &ids).Error; err != nil {
			return nil, err
		}
		for _, id := range ids {
			keys = append(keys, "midjourney:"+strconv.Itoa(id))
		}
		if prefixed && len(ids) == 0 {
			// A retained event can outlive its drawing row. Only fall back to
			// an internal key when no public drawing ID matched.
			keys = append(keys, record)
		}
	}
	for i := range len(keys) {
		keys = append(keys, keys[i]+":refund")
		if strings.HasPrefix(keys[i], "request:") || strings.HasPrefix(keys[i], "task:") {
			keys = append(keys, keys[i]+":fee", keys[i]+":fee:refund")
		}
	}
	return keys, nil
}

// promotionStarEventRecord identifies the original record behind an event. A
// refund points at the record of the consumption it reverses.
func promotionStarEventRecord(event PromotionStarEvent) (string, string) {
	key := event.EventKey
	if event.Kind == PromotionStarKindRefund && event.OriginalEventKey != "" {
		key = event.OriginalEventKey
	}
	for _, prefix := range promotionStarRecordPrefixes {
		if id, ok := strings.CutPrefix(key, prefix+":"); ok && id != "" {
			return prefix, id
		}
	}
	return "other", key
}

// promotionStarResolution reads the administrator decision appended when a
// review was resolved. An event leaves review at most once.
func promotionStarResolution(evidence string) (int, string, string, bool) {
	_, rest, found := strings.Cut(evidence, promotionStarResolutionMarker)
	if !found {
		return 0, "", "", false
	}
	idText, rest, found := strings.Cut(rest, " resolved review as ")
	if !found {
		return 0, "", "", false
	}
	state, reason, found := strings.Cut(rest, ": ")
	adminID, err := strconv.Atoi(idText)
	if !found || err != nil || adminID <= 0 || (state != PromotionStarEventPending && state != PromotionStarEventIgnored) {
		return 0, "", "", false
	}
	return adminID, state, reason, true
}

// promotionStarEventReason derives an exact reason code from stored facts.
// Combinations that cannot be explained exactly return an empty reason. A
// confirmed review that settlement still found ineligible keeps that reason.
func promotionStarEventReason(event PromotionStarEvent, resolvedState string) string {
	switch event.State {
	case PromotionStarEventPending, PromotionStarEventProcessed:
		if event.AutoReviewedAtMS > 0 {
			return "auto_confirmed"
		}
		if resolvedState == PromotionStarEventPending {
			return "admin_confirmed"
		}
	case PromotionStarEventIgnored:
		if resolvedState == PromotionStarEventIgnored {
			return "admin_excluded"
		}
		if amount, err := decimal.NewFromString(event.Quota); err == nil && amount.IsZero() {
			return "zero_amount"
		}
		if event.Kind == PromotionStarKindRefund {
			return "original_not_counted"
		}
		if event.RuleID == 0 {
			return "ineligible_at_settlement"
		}
	case PromotionStarEventReview:
		switch {
		case event.ReviewReason == PromotionStarReviewReservation:
			return "reservation_unconfirmed"
		case strings.Contains(event.InternalEvidence, PromotionStarReviewRealtime):
			return "realtime"
		case strings.Contains(event.InternalEvidence, PromotionStarEvidenceOriginalInReview):
			return "original_in_review"
		case strings.Contains(event.InternalEvidence, PromotionStarEvidenceBatchUpdate):
			return "batch_update"
		case strings.Contains(event.InternalEvidence, PromotionStarEvidenceSettlementUnconfirmed):
			return "settlement_unconfirmed"
		}
	}
	return ""
}

// ListPromotionStarReconciliationEvents returns individual events, including
// those that earned no commission, with derived reasons and record IDs.
func ListPromotionStarReconciliationEvents(q PromotionStarEventQuery) ([]PromotionStarReconciliationEvent, int64, error) {
	query, err := promotionStarEventScope(q)
	if err != nil {
		return nil, 0, err
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	limit := q.Limit
	if limit == 0 {
		limit = 20
	}
	var events []PromotionStarEvent
	if err := query.Order("settled_at_ms DESC, id DESC").Offset(q.Offset).Limit(limit).Find(&events).Error; err != nil {
		return nil, 0, err
	}
	rows := make([]PromotionStarReconciliationEvent, 0, len(events))
	var userIDs, promoterIDs, taskIDs []int
	for _, event := range events {
		row := PromotionStarReconciliationEvent{
			ID: event.ID, Kind: event.Kind, Source: event.Source, State: event.State, OriginalEventID: event.OriginalEventID,
			PromoterUserID: event.PromoterUserID, InviteeUserID: event.UserID, Quota: event.Quota, CommissionQuota: event.CommissionQuota,
			RuleID: event.RuleID, RateBPS: event.RateBPS, SettledAtMS: event.SettledAtMS, CreatedAtMS: event.CreatedAtMS, ProcessedAtMS: event.ProcessedAtMS,
			ReviewActor: event.AutoReviewActor, AutoReviewedAtMS: event.AutoReviewedAtMS, AutoReviewedPolicyVersion: event.AutoReviewedPolicyVersion,
		}
		resolvedBy, resolvedState, resolution, resolved := promotionStarResolution(event.InternalEvidence)
		if resolved {
			row.ResolvedBy, row.ResolutionReason = resolvedBy, resolution
			row.ReviewActor = "ADMINISTRATOR"
		}
		row.Reason = promotionStarEventReason(event, resolvedState)
		row.RecordType, row.RecordID = promotionStarEventRecord(event)
		if row.RecordType == "request" || row.RecordType == "task" {
			row.RecordID, row.AdditionalFee = strings.CutSuffix(row.RecordID, ":fee")
		}
		if id, err := strconv.Atoi(row.RecordID); err == nil && row.RecordType == "midjourney" {
			taskIDs = append(taskIDs, id)
		}
		userIDs = append(userIDs, event.UserID, event.PromoterUserID, row.ResolvedBy)
		promoterIDs = append(promoterIDs, event.PromoterUserID)
		rows = append(rows, row)
	}
	names, err := GetPromotionStarUserNames(userIDs)
	if err != nil {
		return nil, 0, err
	}
	var profiled []int
	if len(promoterIDs) > 0 {
		if err := DB.Model(&PromotionStarProfile{}).Where("user_id IN ?", promoterIDs).Pluck("user_id", &profiled).Error; err != nil {
			return nil, 0, err
		}
	}
	drawings := make(map[string]string, len(taskIDs))
	if len(taskIDs) > 0 {
		var tasks []Midjourney
		if err := DB.Select("id", "mj_id").Where("id IN ?", taskIDs).Find(&tasks).Error; err != nil {
			return nil, 0, err
		}
		for _, task := range tasks {
			drawings[strconv.Itoa(task.Id)] = task.MjId
		}
	}
	for i := range rows {
		row := &rows[i]
		row.InviteeUsername, row.InviteeDisplayName = names[row.InviteeUserID].Username, names[row.InviteeUserID].DisplayName
		row.PromoterUsername, row.PromoterDisplayName = names[row.PromoterUserID].Username, names[row.PromoterUserID].DisplayName
		row.ResolvedByUsername = names[row.ResolvedBy].Username
		row.PromoterHasProfile = slices.Contains(profiled, row.PromoterUserID)
		if row.RecordType != "midjourney" {
			continue
		}
		if drawing := drawings[row.RecordID]; drawing != "" {
			row.RecordID = drawing
		} else {
			row.RecordType, row.RecordID = "other", "midjourney:"+row.RecordID
		}
	}
	return rows, total, nil
}

func ListPromotionStarAdjustments(userID int, q PromotionStarQuery) ([]PromotionStarAdjustmentRecord, int64, error) {
	if userID <= 0 || q.Offset < 0 || q.Limit < 0 || q.Limit > 200 {
		return nil, 0, ErrPromotionStarInvalid
	}
	fromDay, toDay, err := promotionStarDayRange(q)
	if err != nil {
		return nil, 0, err
	}
	query := DB.Model(&PromotionStarLedgerEntry{}).Where("user_id = ? AND kind = ?", userID, PromotionStarKindAdjustment)
	if fromDay != "" {
		query = query.Where("day >= ?", fromDay)
	}
	if toDay != "" {
		query = query.Where("day < ?", toDay)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	limit := q.Limit
	if limit == 0 {
		limit = 20
	}
	rows := make([]PromotionStarAdjustmentRecord, 0)
	if err := query.Select("id", "day", "occurred_at_ms", "commission_quota", "public_reason", "internal_evidence", "operator_id").
		Order("occurred_at_ms DESC, id DESC").Offset(q.Offset).Limit(limit).Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	operators := make([]int, 0, len(rows))
	for _, row := range rows {
		operators = append(operators, row.OperatorID)
	}
	names, err := GetPromotionStarUserNames(operators)
	if err != nil {
		return nil, 0, err
	}
	for i := range rows {
		rows[i].OperatorUsername, rows[i].OperatorDisplayName = names[rows[i].OperatorID].Username, names[rows[i].OperatorID].DisplayName
	}
	return rows, total, nil
}

// GetPromotionStarReconciliation recomputes totals from processed events and
// adjustments independently of the daily aggregates. Reads repeat while the
// worker or an adjustment commits, so a reported mismatch is never a race.
func GetPromotionStarReconciliation(userID int, q PromotionStarQuery) (*PromotionStarReconciliation, error) {
	fromDay, toDay, err := promotionStarDayRange(q)
	if err != nil {
		return nil, err
	}
	if userID <= 0 || fromDay == "" || toDay == "" {
		return nil, ErrPromotionStarInvalid
	}
	progress := func() (int64, int64, error) {
		var processed, adjustments int64
		if err := DB.Model(&PromotionStarEvent{}).Where("promoter_user_id = ? AND state = ?", userID, PromotionStarEventProcessed).Count(&processed).Error; err != nil {
			return 0, 0, err
		}
		err := DB.Model(&PromotionStarLedgerEntry{}).Where("user_id = ? AND kind = ?", userID, PromotionStarKindAdjustment).Count(&adjustments).Error
		return processed, adjustments, err
	}
	var result PromotionStarReconciliation
	for range 3 {
		processedBefore, adjustmentsBefore, err := progress()
		if err != nil {
			return nil, err
		}
		var totals promotionStarTotals
		rows, err := DB.Model(&PromotionStarEvent{}).Select("kind", "quota", "commission_quota").
			Where("promoter_user_id = ? AND state = ? AND settled_at_ms >= ? AND settled_at_ms < ?", userID, PromotionStarEventProcessed, q.FromMS, q.ToMS).Rows()
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var kind, quota, commission string
			if err = rows.Scan(&kind, &quota, &commission); err != nil {
				break
			}
			var basis decimal.Decimal
			if basis, err = decimal.NewFromString(quota); err != nil {
				break
			}
			if kind == PromotionStarKindRefund {
				basis = basis.Neg()
			}
			if err = totals.add(PromotionStarDaily{Kind: kind, BasisQuota: basis.String(), CommissionQuota: commission}); err != nil {
				break
			}
		}
		closeErr := rows.Close()
		if err = errors.Join(err, rows.Err(), closeErr); err != nil {
			return nil, err
		}
		var adjustments []string
		if err := DB.Model(&PromotionStarLedgerEntry{}).Where("user_id = ? AND kind = ? AND day >= ? AND day < ?", userID, PromotionStarKindAdjustment, fromDay, toDay).
			Pluck("commission_quota", &adjustments).Error; err != nil {
			return nil, err
		}
		for _, amount := range adjustments {
			if err := totals.add(PromotionStarDaily{Kind: PromotionStarKindAdjustment, BasisQuota: "0", CommissionQuota: amount}); err != nil {
				return nil, err
			}
		}
		summary, err := GetPromotionStarSummary(userID, q)
		if err != nil {
			return nil, err
		}
		scope, err := promotionStarEventScope(PromotionStarEventQuery{UserID: userID, FromMS: q.FromMS, ToMS: q.ToMS})
		if err != nil {
			return nil, err
		}
		var states []struct {
			State string
			Total int64
		}
		if err := scope.Select("state, COUNT(*) AS total").Group("state").Scan(&states).Error; err != nil {
			return nil, err
		}
		counts := map[string]int64{PromotionStarEventProcessed: 0, PromotionStarEventIgnored: 0, PromotionStarEventReview: 0, PromotionStarEventPending: 0, PromotionStarEventProvisional: 0}
		for _, state := range states {
			counts[state.State] = state.Total
		}
		processedAfter, adjustmentsAfter, err := progress()
		if err != nil {
			return nil, err
		}
		result = PromotionStarReconciliation{Details: totals.summary(userID), Summary: *summary, Counts: counts,
			Stable: processedBefore == processedAfter && adjustmentsBefore == adjustmentsAfter}
		if result.Stable {
			break
		}
	}
	return &result, nil
}

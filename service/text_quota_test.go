package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	hosttypes "github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func promotionStarBillingTestDB(t *testing.T) (*gorm.DB, model.User, model.User) {
	t.Helper()
	var dialector gorm.Dialector = sqlite.Open(filepath.Join(t.TempDir(), "promotion.db") + "?_pragma=busy_timeout(30000)&_pragma=journal_mode(WAL)&_txlock=immediate")
	databaseType := common.DatabaseTypeSQLite
	if dsn := os.Getenv("TEST_PROMOTION_SERVICE_MYSQL_DSN"); dsn != "" {
		dialector = mysql.Open(dsn)
		databaseType = common.DatabaseTypeMySQL
	}
	if dsn := os.Getenv("TEST_PROMOTION_SERVICE_POSTGRES_DSN"); dsn != "" {
		dialector = postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true})
		databaseType = common.DatabaseTypePostgreSQL
	}
	db, err := gorm.Open(dialector, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "promo_service_"}})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(4)
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	oldRedis, oldBatch, oldLogging := common.RedisEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(databaseType, databaseType)
	common.RedisEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled = false, false, false
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.SetDatabaseTypes(oldMain, oldLog)
		common.RedisEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled = oldRedis, oldBatch, oldLogging
		require.NoError(t, sqlDB.Close())
	})
	for _, table := range []any{
		&model.PromotionStarDaily{}, &model.PromotionStarLedgerEntry{}, &model.PromotionStarEvent{}, &model.PromotionStarRule{}, &model.PromotionStarProfile{},
		&model.PromotionStarAutoPolicy{}, &model.PromotionStarAutoPolicyChange{}, &model.PromotionStarFundingCapture{}, &model.PromotionStarWalletIntent{}, &model.PromotionStarWalletReceipt{},
		&model.PromotionStarReviewBatch{}, &model.PromotionStarReviewBatchItem{},
		&model.Task{}, &model.Midjourney{}, &model.SubscriptionOrder{}, &model.UserSubscription{}, &model.SubscriptionPlan{}, &model.Token{}, &model.User{}, &model.Channel{}, &model.Log{},
	} {
		require.NoError(t, db.Migrator().DropTable(table))
		require.NoError(t, db.AutoMigrate(table))
	}
	require.NoError(t, model.InitializePromotionStar(db))
	promoter := model.User{Username: "promotion-owner", AffCode: "promo-own", Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&promoter).Error)
	invitee := model.User{Username: "promotion-invitee", AffCode: "promo-inv", InviterId: promoter.Id, Quota: 10000, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&invitee).Error)
	_, err = model.SetPromotionStarProfile(model.PromotionStarProfileInput{UserID: promoter.Id, Status: model.PromotionStarStatusActive, RateBPS: 1250, EffectiveAtMS: time.Now().Add(-time.Hour).UnixMilli(), OperatorID: promoter.Id, Reason: "Enable promotion statistics"})
	require.NoError(t, err)
	return db, promoter, invitee
}

func TestPromotionStarWalletSettlementIsIndependentOfRequestLogs(t *testing.T) {
	_, promoter, invitee := promotionStarBillingTestDB(t)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	info := &relaycommon.RelayInfo{UserId: invitee.Id, RequestId: "promotion-wallet-settlement", IsPlayground: true, ForcePreConsume: true, UserSetting: dto.UserSetting{BillingPreference: "wallet_only"}}
	require.Nil(t, PreConsumeBilling(ctx, 1600, info))
	require.NoError(t, model.ProcessPromotionStarEvents(100))
	summary, err := model.GetPromotionStarSummary(promoter.Id, model.PromotionStarQuery{})
	require.NoError(t, err)
	assert.Equal(t, "0", summary.ConsumptionQuota, "reservations are not final consumption")
	require.NoError(t, SettleBilling(ctx, info, 1600))
	require.NoError(t, SettleBilling(ctx, info, 1600))
	require.NoError(t, model.ProcessPromotionStarEvents(100))
	summary, err = model.GetPromotionStarSummary(promoter.Id, model.PromotionStarQuery{})
	require.NoError(t, err)
	assert.Equal(t, "1600", summary.ConsumptionQuota)
	assert.Equal(t, "200", summary.NetCommissionQuota)
	remaining, err := model.GetUserQuota(invitee.Id, true)
	require.NoError(t, err)
	assert.Equal(t, 8400, remaining, "commission processing must never debit the wallet")
}

func TestPromotionStarTaskCountsOnlyFinalConsumptionAndReversesOriginalRate(t *testing.T) {
	db, promoter, invitee := promotionStarBillingTestDB(t)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/v1/videos", nil)
	info := &relaycommon.RelayInfo{UserId: invitee.Id, RequestId: "promotion-task-request", IsPlayground: true, ForcePreConsume: true, UserSetting: dto.UserSetting{BillingPreference: "wallet_only"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{PublicTaskID: "promotion-task"}}
	require.Nil(t, PreConsumeBilling(ctx, 1600, info))
	require.NoError(t, SettleBilling(ctx, info, 1600))
	task := &model.Task{TaskID: "promotion-task", UserId: invitee.Id, Quota: 1600, Status: model.TaskStatusInProgress, PrivateData: model.TaskPrivateData{BillingSource: BillingSourceWallet}}
	require.NoError(t, db.Create(task).Error)
	require.NoError(t, model.ProcessPromotionStarEvents(100))
	summary, err := model.GetPromotionStarSummary(promoter.Id, model.PromotionStarQuery{})
	require.NoError(t, err)
	assert.Equal(t, "0", summary.NetCommissionQuota)
	_, err = model.SetPromotionStarProfile(model.PromotionStarProfileInput{UserID: promoter.Id, Status: model.PromotionStarStatusActive, RateBPS: 2000, EffectiveAtMS: time.Now().UnixMilli(), OperatorID: promoter.Id, Reason: "New rate for final settlement"})
	require.NoError(t, err)
	task.Status = model.TaskStatusSuccess
	RecalculateTaskQuota(ctx, task, 1000, common.NewMessage("Final task consumption"))
	RecordPromotionStarTaskCompletion(task)
	require.NoError(t, model.ProcessPromotionStarEvents(100))
	summary, err = model.GetPromotionStarSummary(promoter.Id, model.PromotionStarQuery{})
	require.NoError(t, err)
	assert.Equal(t, "1000", summary.ConsumptionQuota)
	assert.Equal(t, "200", summary.NetCommissionQuota)
	_, err = model.SetPromotionStarProfile(model.PromotionStarProfileInput{UserID: promoter.Id, Status: model.PromotionStarStatusSuspended, RateBPS: 5000, EffectiveAtMS: time.Now().UnixMilli(), OperatorID: promoter.Id, Reason: "Suspend new commissions"})
	require.NoError(t, err)
	require.True(t, RefundTaskQuota(ctx, task, "Refund final consumption"))
	require.True(t, RefundTaskQuota(ctx, task, "Repeated refund is a no-op"))
	require.NoError(t, model.ProcessPromotionStarEvents(100))
	summary, err = model.GetPromotionStarSummary(promoter.Id, model.PromotionStarQuery{})
	require.NoError(t, err)
	assert.Equal(t, "1000", summary.RefundQuota)
	assert.Equal(t, "200", summary.ReversalQuota)
	assert.Equal(t, "0", summary.NetCommissionQuota)
	remaining, err := model.GetUserQuota(invitee.Id, true)
	require.NoError(t, err)
	assert.Equal(t, 10000, remaining)
}

func TestPromotionStarBatchSettlementRemainsReviewable(t *testing.T) {
	_, promoter, invitee := promotionStarBillingTestDB(t)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	info := &relaycommon.RelayInfo{UserId: invitee.Id, RequestId: "promotion-batch", IsPlayground: true, ForcePreConsume: true, UserSetting: dto.UserSetting{BillingPreference: "wallet_only"}}
	require.Nil(t, PreConsumeBilling(ctx, 500, info))
	common.BatchUpdateEnabled = true
	require.NoError(t, SettleBilling(ctx, info, 500))
	require.NoError(t, model.ProcessPromotionStarEvents(100))
	summary, err := model.GetPromotionStarSummary(promoter.Id, model.PromotionStarQuery{})
	require.NoError(t, err)
	assert.Equal(t, "0", summary.ConsumptionQuota)
	events, total, err := model.ListPromotionStarEvents(model.PromotionStarEventQuery{UserID: promoter.Id, State: model.PromotionStarEventReview})
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	assert.Equal(t, "500", events[0].Quota)
	assert.Greater(t, events[0].SettledAtMS, int64(0))
}

func TestPromotionStarBalancePurchaseCountsPriceNotSubscriptionAllowance(t *testing.T) {
	db, promoter, invitee := promotionStarBillingTestDB(t)
	plan := model.SubscriptionPlan{Title: "promotion-plan", PriceAmount: 0.01, Enabled: true, DurationUnit: model.SubscriptionDurationMonth, DurationValue: 1, TotalAmount: 1_000_000}
	require.NoError(t, db.Create(&plan).Error)
	require.NoError(t, model.PurchaseSubscriptionWithBalance(invitee.Id, plan.Id))
	require.NoError(t, model.ProcessPromotionStarEvents(100))
	summary, err := model.GetPromotionStarSummary(promoter.Id, model.PromotionStarQuery{})
	require.NoError(t, err)
	assert.Equal(t, "5000", summary.ConsumptionQuota)
	assert.Equal(t, "625", summary.NetCommissionQuota)
	var subscription model.UserSubscription
	require.NoError(t, db.Where("user_id = ?", invitee.Id).First(&subscription).Error)
	assert.EqualValues(t, 1_000_000, subscription.AmountTotal)
	info := &relaycommon.RelayInfo{UserId: invitee.Id, RequestId: "promotion-subscription-use", BillingSource: BillingSourceSubscription, SubscriptionId: subscription.Id, IsPlayground: true}
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	require.NoError(t, SettleBilling(ctx, info, 2000))
	require.NoError(t, model.ProcessPromotionStarEvents(100))
	summary, err = model.GetPromotionStarSummary(promoter.Id, model.PromotionStarQuery{})
	require.NoError(t, err)
	assert.Equal(t, "5000", summary.ConsumptionQuota, "subscription allowance must not earn commission twice")
	wallet, err := model.GetUserQuota(invitee.Id, true)
	require.NoError(t, err)
	assert.Equal(t, 5000, wallet)
}

func TestPromotionStarRealtimeSettlementRequiresReconciliation(t *testing.T) {
	db, promoter, invitee := promotionStarBillingTestDB(t)
	require.NoError(t, db.Create(&model.PromotionStarAutoPolicy{UserID: promoter.Id, Enabled: true, Version: 1, EffectiveAtMS: time.Now().UnixMilli()}).Error)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("GET", "/v1/realtime", nil)
	info := &relaycommon.RelayInfo{UserId: invitee.Id, RequestId: "promotion-realtime", RelayFormat: types.RelayFormatOpenAIRealtime, IsPlayground: true, ForcePreConsume: true, UserSetting: dto.UserSetting{BillingPreference: "wallet_only"}}
	require.Nil(t, PreConsumeBilling(ctx, 500, info))
	require.NoError(t, PostConsumeQuota(info, 700, 0, false))
	require.NoError(t, SettleBilling(ctx, info, 700))
	require.NoError(t, SettleBilling(ctx, info, 700))
	require.NoError(t, model.ProcessPromotionStarAutoReviews(100))
	require.NoError(t, model.ProcessPromotionStarEvents(100))
	summary, err := model.GetPromotionStarSummary(promoter.Id, model.PromotionStarQuery{})
	require.NoError(t, err)
	assert.Equal(t, "0", summary.NetCommissionQuota, "separate realtime debits must not be silently treated as reconciled usage")
	events, count, err := model.ListPromotionStarEvents(model.PromotionStarEventQuery{UserID: promoter.Id})
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	assert.Equal(t, model.PromotionStarEventReview, events[0].State)
	wallet, err := model.GetUserQuota(invitee.Id, true)
	require.NoError(t, err)
	assert.Equal(t, 8600, wallet, "promotion integration preserves the host funding operations")
}

func TestPromotionStarFailureDoesNotCancelExistingWalletRefund(t *testing.T) {
	db, _, invitee := promotionStarBillingTestDB(t)
	task := &model.Task{TaskID: "promotion-refund-outage", UserId: invitee.Id, Quota: 500, Status: model.TaskStatusFailure, PrivateData: model.TaskPrivateData{BillingSource: BillingSourceWallet}}
	require.NoError(t, db.Create(task).Error)
	mj := &model.Midjourney{UserId: invitee.Id, MjId: "promotion-mj-outage", Quota: 500}
	require.NoError(t, db.Create(mj).Error)
	const callback = "promotion_event_query_outage"
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table == "promo_service_promotion_star_events" {
			tx.AddError(errors.New("promotion event store unavailable"))
		}
	}))
	t.Cleanup(func() { require.NoError(t, db.Callback().Query().Remove(callback)) })
	require.True(t, RefundTaskQuota(context.Background(), task, "Refund despite reporting outage"))
	require.True(t, RefundMidjourneyQuota(context.Background(), mj, "Refund despite reporting outage"))
	wallet, err := model.GetUserQuota(invitee.Id, true)
	require.NoError(t, err)
	assert.Equal(t, 11000, wallet)
}

func TestPromotionStarIntentFailureKeepsMidjourneyFundingConsistent(t *testing.T) {
	db, _, invitee := promotionStarBillingTestDB(t)
	task := &model.Midjourney{UserId: invitee.Id, MjId: "promotion-mj-capture", Quota: 500}
	require.NoError(t, db.Create(task).Error)
	const callback = "promotion_event_insert_outage"
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table == "promo_service_promotion_star_events" {
			tx.AddError(errors.New("promotion event store unavailable"))
		}
	}))
	t.Cleanup(func() { require.NoError(t, db.Callback().Create().Remove(callback)) })
	funded, err := SettleMidjourneyTaskBilling(&relaycommon.RelayInfo{UserId: invitee.Id, IsPlayground: true}, task, true)
	require.NoError(t, err)
	assert.True(t, funded, "reporting cannot cancel an accepted task's wallet settlement")
	wallet, err := model.GetUserQuota(invitee.Id, true)
	require.NoError(t, err)
	assert.Equal(t, 9500, wallet)
	require.True(t, RefundMidjourneyQuota(context.Background(), task, "Later task failure"))
	wallet, err = model.GetUserQuota(invitee.Id, true)
	require.NoError(t, err)
	assert.Equal(t, 10000, wallet, "refund must never credit a charge that did not happen")
}

func TestPromotionStarAdditionalWalletFeeUsesIndependentConsumption(t *testing.T) {
	db, promoter, invitee := promotionStarBillingTestDB(t)
	require.NoError(t, db.Create(&model.PromotionStarAutoPolicy{UserID: promoter.Id, Enabled: true, Version: 1, EffectiveAtMS: time.Now().UnixMilli()}).Error)
	settings := model_setting.GetGrokSettings()
	previous := *settings
	settings.ViolationDeductionEnabled, settings.ViolationDeductionAmount = true, 0.001
	t.Cleanup(func() { *settings = previous })
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	info := &relaycommon.RelayInfo{UserId: invitee.Id, RequestId: "promotion-fee", IsPlayground: true, ForcePreConsume: true, UserSetting: dto.UserSetting{BillingPreference: "wallet_only"}, StartTime: time.Now(), PriceData: hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}}, ChannelMeta: &relaycommon.ChannelMeta{}}
	require.Nil(t, PreConsumeBilling(ctx, 300, info))
	require.NoError(t, SettleBilling(ctx, info, 300))
	require.True(t, ChargeViolationFeeIfNeeded(ctx, info, types.NewError(errors.New("upstream policy fee"), types.ErrorCodeViolationFeeGrokCSAM)))
	require.NoError(t, model.ProcessPromotionStarEvents(100))
	summary, err := model.GetPromotionStarSummary(promoter.Id, model.PromotionStarQuery{})
	require.NoError(t, err)
	assert.Equal(t, "800", summary.ConsumptionQuota)
	assert.Equal(t, "100", summary.NetCommissionQuota)
	for key, delta := range map[string]string{"request:promotion-fee": "-300", "request:promotion-fee:fee": "-500"} {
		event, err := model.GetPromotionStarEvent(key)
		require.NoError(t, err)
		assert.Zero(t, event.FundingInvalidAtMS)
		var receipts []model.PromotionStarWalletReceipt
		require.NoError(t, db.Where("event_id = ?", event.ID).Find(&receipts).Error)
		require.Len(t, receipts, 1, "base charge and fee must not share a trace")
		assert.Equal(t, delta, receipts[0].Delta)
	}
}

func TestPromotionStarRefundPreservesIntentAcrossReviewConfirmation(t *testing.T) {
	for _, approveBeforeRefund := range []bool{false, true} {
		t.Run(fmt.Sprintf("approve_before_refund=%t", approveBeforeRefund), func(t *testing.T) {
			db, promoter, invitee := promotionStarBillingTestDB(t)
			settledAt := time.Now().UnixMilli()
			original, err := model.RecordPromotionStarEvent(nil, model.PromotionStarEventInput{EventKey: "task:review-refund", UserID: invitee.Id, Kind: model.PromotionStarKindConsumption, Source: model.PromotionStarSourceWalletUsage, Quota: "1000", SettledAtMS: settledAt, State: model.PromotionStarEventReview})
			require.NoError(t, err)
			task := &model.Task{TaskID: "review-refund", UserId: invitee.Id, Quota: 1000, Status: model.TaskStatusFailure, PrivateData: model.TaskPrivateData{BillingSource: BillingSourceWallet}}
			require.NoError(t, db.Create(task).Error)
			const callback = "approve_consumption_during_refund"
			if approveBeforeRefund {
				require.NoError(t, db.Callback().Create().After("gorm:commit_or_rollback_transaction").Register(callback, func(tx *gorm.DB) {
					if tx.Statement.Table == "promo_service_promotion_star_events" {
						if event, ok := tx.Statement.Dest.(*model.PromotionStarEvent); ok && event.Kind == model.PromotionStarKindRefund {
							_, err := model.FinalizePromotionStarEvent(tx, original.EventKey, model.PromotionStarFinalizeInput{Quota: original.Quota, SettledAtMS: original.SettledAtMS, State: model.PromotionStarEventPending})
							tx.AddError(err)
						}
					}
				}))
				t.Cleanup(func() { require.NoError(t, db.Callback().Create().Remove(callback)) })
			}
			require.True(t, RefundTaskQuota(context.Background(), task, "Refund reviewed consumption"))
			if !approveBeforeRefund {
				_, err = model.FinalizePromotionStarEvent(nil, original.EventKey, model.PromotionStarFinalizeInput{Quota: original.Quota, SettledAtMS: original.SettledAtMS, State: model.PromotionStarEventPending})
				require.NoError(t, err)
				refund, err := model.GetPromotionStarEvent(original.EventKey + ":refund")
				require.NoError(t, err)
				assert.Equal(t, model.PromotionStarEventReview, refund.State)
				_, err = model.FinalizePromotionStarEvent(nil, refund.EventKey, model.PromotionStarFinalizeInput{Quota: refund.Quota, SettledAtMS: refund.SettledAtMS, State: model.PromotionStarEventPending})
				require.NoError(t, err)
			}
			require.NoError(t, model.ProcessPromotionStarEvents(100))
			summary, err := model.GetPromotionStarSummary(promoter.Id, model.PromotionStarQuery{})
			require.NoError(t, err)
			assert.Equal(t, "1000", summary.RefundQuota)
			assert.Equal(t, "0", summary.NetCommissionQuota)
		})
	}
}

func TestPromotionStarMidjourneyBatchCompletionRetainsFinalFacts(t *testing.T) {
	_, promoter, invitee := promotionStarBillingTestDB(t)
	key := "midjourney:123"
	require.NoError(t, beginPromotionWalletConsumption(invitee.Id, key))
	require.NoError(t, model.RecordPromotionStarReservation(nil, key, "1000", false))
	RecordPromotionStarMidjourneyCompletion(&model.Midjourney{Id: 123, UserId: invitee.Id, Quota: 1000, Status: "SUCCESS"})
	event, err := model.GetPromotionStarEvent(key)
	require.NoError(t, err)
	assert.Equal(t, model.PromotionStarEventReview, event.State)
	assert.Equal(t, "1000", event.Quota)
	assert.Greater(t, event.SettledAtMS, int64(0))
	assert.Equal(t, promoter.Id, event.PromoterUserID)
}

func TestPromotionStarServiceWalletTraceCoversTheCompleteFundingCycle(t *testing.T) {
	for _, tc := range []struct {
		name          string
		reserve       int
		beforeSubmit  int
		tokenRollback bool
		actual        int
		deltas        []string
	}{
		{name: "exact reservation", actual: 500, deltas: []string{"-500"}},
		{name: "normal reserve and extra settlement debit", reserve: 700, actual: 900, deltas: []string{"-500", "-200", "-200"}},
		{name: "submit reserve and settlement credit", beforeSubmit: 800, actual: 300, deltas: []string{"-500", "-300", "500"}},
		{name: "token failure rolls funding back", reserve: 800, tokenRollback: true, actual: 500, deltas: []string{"-500", "-300", "300"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, promoter, invitee := promotionStarBillingTestDB(t)
			require.NoError(t, db.Create(&model.PromotionStarAutoPolicy{UserID: promoter.Id, Enabled: true, Version: 1, EffectiveAtMS: time.Now().UnixMilli()}).Error)
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
			info := &relaycommon.RelayInfo{UserId: invitee.Id, RequestId: "full-wallet-cycle", IsPlayground: !tc.tokenRollback, ForcePreConsume: true, UserSetting: dto.UserSetting{BillingPreference: "wallet_only"}}
			if tc.tokenRollback {
				token := &model.Token{UserId: invitee.Id, Key: "promotion-reserve-rollback", Status: common.TokenStatusEnabled, RemainQuota: 500}
				require.NoError(t, db.Create(token).Error)
				info.TokenId, info.TokenKey = token.Id, token.Key
			}
			require.Nil(t, PreConsumeBilling(ctx, 500, info))
			if tc.reserve > 0 {
				err := info.Billing.Reserve(tc.reserve)
				if tc.tokenRollback {
					require.Error(t, err)
					assert.Equal(t, 500, info.Billing.GetPreConsumedQuota())
				} else {
					require.NoError(t, err)
				}
			}
			if tc.beforeSubmit > 0 {
				require.NoError(t, info.Billing.ReserveBeforeSubmit(tc.beforeSubmit))
			}
			require.NoError(t, SettleBilling(ctx, info, tc.actual))
			require.NoError(t, SettleBilling(ctx, info, tc.actual))
			assert.False(t, info.Billing.NeedsRefund(), "even a no-delta settlement commits funding")
			info.Billing.Refund(ctx)

			event, err := model.GetPromotionStarEvent("request:full-wallet-cycle")
			require.NoError(t, err)
			assert.EqualValues(t, 1, event.AutoReviewPolicyVersion)
			assert.Zero(t, event.FundingInvalidAtMS)
			var capture model.PromotionStarFundingCapture
			require.NoError(t, db.Where("event_id = ? AND phase = ?", event.ID, model.PromotionStarFundingCharge).First(&capture).Error)
			assert.True(t, capture.Successful)
			assert.Greater(t, capture.SealedAtMS, int64(0))
			assert.Equal(t, fmt.Sprint(tc.actual), capture.FinalQuota)
			assert.Equal(t, len(tc.deltas), capture.OperationCount)
			var receipts []model.PromotionStarWalletReceipt
			require.NoError(t, db.Where("event_id = ?", event.ID).Find(&receipts).Error)
			deltas := make([]string, 0, len(receipts))
			for _, receipt := range receipts {
				assert.Equal(t, model.PromotionStarFundingCharge, receipt.Phase)
				assert.Equal(t, invitee.Id, receipt.UserID)
				deltas = append(deltas, receipt.Delta)
			}
			assert.ElementsMatch(t, tc.deltas, deltas, "every actual debit, credit and token-failure rollback has its own receipt")
			wallet, err := model.GetUserQuota(invitee.Id, true)
			require.NoError(t, err)
			assert.Equal(t, 10000-tc.actual, wallet)
		})
	}
}

func TestPromotionStarAutoReviewUsesCommittedServiceReservationReceipts(t *testing.T) {
	db, promoter, invitee := promotionStarBillingTestDB(t)
	require.NoError(t, db.Create(&model.PromotionStarAutoPolicy{UserID: promoter.Id, Enabled: true, Version: 1, EffectiveAtMS: time.Now().UnixMilli()}).Error)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/v1/images/generations", nil)
	info := &relaycommon.RelayInfo{UserId: invitee.Id, RequestId: "receipt-auto-review", IsPlayground: true, ForcePreConsume: true, UserSetting: dto.UserSetting{BillingPreference: "wallet_only"}}
	// Without Redis, the atomic reserve commits synchronously even in batch mode.
	common.BatchUpdateEnabled = true
	require.Nil(t, PreConsumeBilling(ctx, 500, info))
	require.NoError(t, info.Billing.ReserveBeforeSubmit(800))
	require.NoError(t, SettleBilling(ctx, info, 800))
	event, err := model.GetPromotionStarEvent("request:receipt-auto-review")
	require.NoError(t, err)
	assert.Equal(t, model.PromotionStarEventReview, event.State)
	require.NoError(t, model.ProcessPromotionStarAutoReviews(100))
	require.NoError(t, model.ProcessPromotionStarAutoReviews(100))
	require.NoError(t, model.ProcessPromotionStarEvents(100))
	event, err = model.GetPromotionStarEvent(event.EventKey)
	require.NoError(t, err)
	assert.Equal(t, model.PromotionStarEventProcessed, event.State)
	assert.Greater(t, event.AutoReviewedAtMS, int64(0))
	summary, err := model.GetPromotionStarSummary(promoter.Id, model.PromotionStarQuery{})
	require.NoError(t, err)
	assert.Equal(t, "800", summary.ConsumptionQuota)
	assert.Equal(t, "100", summary.NetCommissionQuota)
	wallet, err := model.GetUserQuota(invitee.Id, true)
	require.NoError(t, err)
	assert.Equal(t, 9200, wallet, "review processing never executes or repeats funding")
}

func TestPromotionStarTerminalTaskTraceCoversAdjustmentsAndRefunds(t *testing.T) {
	for _, tc := range []struct {
		name      string
		actual    int
		failed    bool
		immediate bool
	}{
		{name: "success without a delta", actual: 500},
		{name: "success with an additional debit", actual: 800},
		{name: "success with a partial credit", actual: 300},
		{name: "terminal failure refunds the reservation", failed: true},
		{name: "immediate success has an explicit wallet barrier", actual: 500, immediate: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, promoter, invitee := promotionStarBillingTestDB(t)
			require.NoError(t, db.Create(&model.PromotionStarAutoPolicy{UserID: promoter.Id, Enabled: true, Version: 1, EffectiveAtMS: time.Now().UnixMilli()}).Error)
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest("POST", "/v1/videos", nil)
			info := &relaycommon.RelayInfo{UserId: invitee.Id, RequestId: "terminal-trace", IsPlayground: true, ForcePreConsume: true, UserSetting: dto.UserSetting{BillingPreference: "wallet_only"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{PublicTaskID: "terminal-trace"}}
			require.Nil(t, PreConsumeBilling(ctx, 500, info))
			common.BatchUpdateEnabled = true
			require.NoError(t, SettleBilling(ctx, info, 500))
			common.BatchUpdateEnabled = false
			task := &model.Task{TaskID: "terminal-trace", UserId: invitee.Id, Quota: 500, Status: model.TaskStatusInProgress, PrivateData: model.TaskPrivateData{BillingSource: BillingSourceWallet}}
			require.NoError(t, db.Create(task).Error)
			var completions int64
			require.NoError(t, db.Model(&model.PromotionStarFundingCapture{}).Where("phase = ?", model.PromotionStarFundingCompletion).Count(&completions).Error)
			assert.Zero(t, completions, "submission only seals its reservation")
			fromStatus := task.Status
			task.Status = model.TaskStatusSuccess
			if tc.failed {
				task.Status = model.TaskStatusFailure
			}
			won, err := task.UpdateWithStatus(fromStatus)
			require.NoError(t, err)
			require.True(t, won)
			if tc.immediate {
				RecordPromotionStarImmediateTaskCompletion(info, task)
				RecordPromotionStarImmediateTaskCompletion(info, task)
			} else {
				finalizeTerminalTask(ctx, &mockAdaptor{adjustReturn: tc.actual}, task, &relaycommon.TaskInfo{Status: string(task.Status)})
			}
			event, err := model.GetPromotionStarEvent("task:terminal-trace")
			require.NoError(t, err)
			assert.Equal(t, fmt.Sprint(tc.actual), event.Quota)
			assert.Zero(t, event.FundingInvalidAtMS)
			var captures []model.PromotionStarFundingCapture
			require.NoError(t, db.Where("event_id = ?", event.ID).Order("id ASC").Find(&captures).Error)
			require.Len(t, captures, 2)
			assert.Equal(t, model.PromotionStarFundingReservation, captures[0].Phase)
			assert.Equal(t, "500", captures[0].FinalQuota)
			assert.Equal(t, model.PromotionStarFundingCompletion, captures[1].Phase)
			assert.Equal(t, fmt.Sprint(tc.actual), captures[1].FinalQuota)
			assert.True(t, captures[1].Successful)
			assert.Greater(t, captures[1].SealedAtMS, int64(0))
			var receipts []model.PromotionStarWalletReceipt
			require.NoError(t, db.Where("event_id = ?", event.ID).Find(&receipts).Error)
			net := decimal.Zero
			for _, receipt := range receipts {
				delta, err := decimal.NewFromString(receipt.Delta)
				require.NoError(t, err)
				net = net.Add(delta)
			}
			assert.Equal(t, fmt.Sprint(-tc.actual), net.String())
			require.NoError(t, model.ProcessPromotionStarAutoReviews(100))
			require.NoError(t, model.ProcessPromotionStarEvents(100))
			if !tc.failed {
				event, err = model.GetPromotionStarEvent(event.EventKey)
				require.NoError(t, err)
				assert.Equal(t, model.PromotionStarEventProcessed, event.State)
				original := *event
				// A later refund is a new funding owner; the original settled
				// quota and historical eligibility must never be replaced.
				require.True(t, RefundTaskQuota(ctx, task, "Independent refund after final consumption"))
				refund, err := model.GetPromotionStarEvent(event.EventKey + ":refund")
				require.NoError(t, err)
				var refundCapture model.PromotionStarFundingCapture
				require.NoError(t, db.Where("event_id = ?", refund.ID).First(&refundCapture).Error)
				assert.Equal(t, model.PromotionStarFundingRefund, refundCapture.Phase)
				assert.Equal(t, fmt.Sprint(tc.actual), refundCapture.FinalQuota)
				assert.True(t, refundCapture.Successful)
				event, err = model.GetPromotionStarEvent(event.EventKey)
				require.NoError(t, err)
				assert.Equal(t, original.Quota, event.Quota)
				assert.Equal(t, original.SettledAtMS, event.SettledAtMS)
				assert.Equal(t, original.RuleID, event.RuleID)
				assert.Equal(t, original.RateBPS, event.RateBPS)
			}
			wallet, err := model.GetUserQuota(invitee.Id, true)
			require.NoError(t, err)
			assert.Equal(t, 10000, wallet)
		})
	}
}

func TestPromotionStarStatusOnlyCompletionCannotInventTerminalFunding(t *testing.T) {
	for _, batch := range []bool{false, true} {
		t.Run(fmt.Sprintf("batch=%t", batch), func(t *testing.T) {
			db, promoter, invitee := promotionStarBillingTestDB(t)
			require.NoError(t, db.Create(&model.PromotionStarAutoPolicy{UserID: promoter.Id, Enabled: true, Version: 1, EffectiveAtMS: time.Now().UnixMilli()}).Error)
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest("POST", "/v1/videos", nil)
			info := &relaycommon.RelayInfo{UserId: invitee.Id, RequestId: "terminal-crash", IsPlayground: true, ForcePreConsume: true, UserSetting: dto.UserSetting{BillingPreference: "wallet_only"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{PublicTaskID: "terminal-crash"}}
			require.Nil(t, PreConsumeBilling(ctx, 500, info))
			common.BatchUpdateEnabled = batch
			require.NoError(t, SettleBilling(ctx, info, 500))
			common.BatchUpdateEnabled = false
			// A status CAS can commit while the process dies before its funding delta.
			task := &model.Task{TaskID: "terminal-crash", UserId: invitee.Id, Quota: 500, Status: model.TaskStatusSuccess, PrivateData: model.TaskPrivateData{BillingSource: BillingSourceWallet}}
			require.NoError(t, db.Create(task).Error)
			RecordPromotionStarTaskCompletion(task)
			require.NoError(t, model.ProcessPromotionStarAutoReviews(100))
			event, err := model.GetPromotionStarEvent("task:terminal-crash")
			require.NoError(t, err)
			assert.Equal(t, model.PromotionStarEventReview, event.State)
			assert.Zero(t, event.AutoReviewedAtMS)
			if !batch {
				assert.True(t, event.ReservationConfirmed, "a durable reservation alone is not complete terminal funding")
			}
			var completions int64
			require.NoError(t, db.Model(&model.PromotionStarFundingCapture{}).Where("event_id = ? AND phase = ?", event.ID, model.PromotionStarFundingCompletion).Count(&completions).Error)
			assert.Zero(t, completions)
		})
	}
}

func TestPromotionStarReceiptFailureDoesNotChangeAcceptedTaskFunding(t *testing.T) {
	db, promoter, invitee := promotionStarBillingTestDB(t)
	require.NoError(t, db.Create(&model.PromotionStarAutoPolicy{UserID: promoter.Id, Enabled: true, Version: 1, EffectiveAtMS: time.Now().UnixMilli()}).Error)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/v1/videos", nil)
	info := &relaycommon.RelayInfo{UserId: invitee.Id, RequestId: "receipt-outage", IsPlayground: true, ForcePreConsume: true, UserSetting: dto.UserSetting{BillingPreference: "wallet_only"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{PublicTaskID: "receipt-outage"}}
	require.Nil(t, PreConsumeBilling(ctx, 500, info))
	common.BatchUpdateEnabled = true
	require.NoError(t, SettleBilling(ctx, info, 500))
	common.BatchUpdateEnabled = false
	task := &model.Task{TaskID: "receipt-outage", UserId: invitee.Id, Quota: 500, Status: model.TaskStatusSuccess, PrivateData: model.TaskPrivateData{BillingSource: BillingSourceWallet}}
	require.NoError(t, db.Create(task).Error)
	const callback = "promotion_receipt_store_outage"
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table == "promo_service_promotion_star_wallet_receipts" {
			tx.AddError(errors.New("receipt store unavailable"))
		}
	}))
	t.Cleanup(func() { require.NoError(t, db.Callback().Create().Remove(callback)) })
	RecalculateTaskQuota(ctx, task, 800, common.NewMessage("Accepted extra charge despite receipt outage"))
	var stored model.Task
	require.NoError(t, db.First(&stored, task.ID).Error)
	assert.Equal(t, 800, stored.Quota)
	wallet, err := model.GetUserQuota(invitee.Id, true)
	require.NoError(t, err)
	assert.Equal(t, 9200, wallet)
	require.NoError(t, model.ProcessPromotionStarAutoReviews(100))
	event, err := model.GetPromotionStarEvent("task:receipt-outage")
	require.NoError(t, err)
	assert.Zero(t, event.AutoReviewedAtMS)
	assert.Greater(t, event.FundingInvalidAtMS, int64(0))
}

func TestPromotionStarRefundEvidenceFailureDoesNotReleaseCommission(t *testing.T) {
	for _, route := range []string{"task", "midjourney"} {
		for _, tc := range []struct {
			name        string
			independent bool
			quotaWrite  bool
		}{
			{name: "terminal failure receipt unavailable"},
			{name: "independent refund receipt unavailable", independent: true},
			{name: "terminal failure quota write unavailable", quotaWrite: true},
			{name: "independent refund quota write unavailable", independent: true, quotaWrite: true},
		} {
			t.Run(route+"/"+tc.name, func(t *testing.T) {
				db, promoter, invitee := promotionStarBillingTestDB(t)
				require.NoError(t, db.Create(&model.PromotionStarAutoPolicy{UserID: promoter.Id, Enabled: true, Version: 1, EffectiveAtMS: time.Now().UnixMilli()}).Error)
				token := &model.Token{UserId: invitee.Id, Key: "refund-evidence", Status: common.TokenStatusEnabled, RemainQuota: 1000}
				require.NoError(t, db.Create(token).Error)
				channel := &model.Channel{Name: "refund-evidence", Key: "upstream-key", Status: common.ChannelStatusEnabled}
				require.NoError(t, db.Create(channel).Error)
				ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
				ctx.Request = httptest.NewRequest("POST", "/v1/videos", nil)
				info := &relaycommon.RelayInfo{UserId: invitee.Id, TokenId: token.Id, TokenKey: token.Key, ForcePreConsume: true, UserSetting: dto.UserSetting{BillingPreference: "wallet_only"}, ChannelMeta: &relaycommon.ChannelMeta{ChannelId: channel.Id}}
				var task *model.Task
				var mj *model.Midjourney
				var key, taskTable string
				if route == "task" {
					info.RequestId = "refund-evidence"
					info.TaskRelayInfo = &relaycommon.TaskRelayInfo{PublicTaskID: "refund-evidence"}
					require.Nil(t, PreConsumeBilling(ctx, 500, info))
					require.NoError(t, SettleBilling(ctx, info, 500))
					task = &model.Task{TaskID: "refund-evidence", UserId: invitee.Id, ChannelId: channel.Id, Quota: 500, Status: model.TaskStatusInProgress, PrivateData: model.TaskPrivateData{BillingSource: BillingSourceWallet, TokenId: token.Id}}
					require.NoError(t, db.Create(task).Error)
					prior := task.Status
					task.Status = model.TaskStatusFailure
					if tc.independent {
						task.Status = model.TaskStatusSuccess
					}
					won, err := task.UpdateWithStatus(prior)
					require.NoError(t, err)
					require.True(t, won)
					if tc.independent {
						RecordPromotionStarImmediateTaskCompletion(info, task)
					}
					key, taskTable = "task:refund-evidence", "promo_service_tasks"
				} else {
					mj = &model.Midjourney{UserId: invitee.Id, MjId: "refund-evidence", ChannelId: channel.Id, BillingChannelId: channel.Id, Quota: 500, Status: "IN_PROGRESS"}
					require.NoError(t, db.Create(mj).Error)
					funded, err := SettleMidjourneyTaskBilling(info, mj, true)
					require.NoError(t, err)
					require.True(t, funded)
					prior := mj.Status
					mj.Status = "FAILURE"
					if tc.independent {
						mj.Status = "SUCCESS"
					}
					won, err := mj.UpdateWithStatus(prior)
					require.NoError(t, err)
					require.True(t, won)
					if tc.independent {
						RecordPromotionStarMidjourneyCompletion(mj)
					}
					key, taskTable = fmt.Sprintf("midjourney:%d", mj.Id), "promo_service_midjourneys"
				}
				seedChargedAccounting(t, invitee.Id, channel.Id, token.Id, 500, 1)
				wantCommission := "0"
				if tc.independent {
					require.NoError(t, model.ProcessPromotionStarEvents(100))
					wantCommission = "62.5"
				}
				before, err := model.GetPromotionStarSummary(promoter.Id, model.PromotionStarQuery{})
				require.NoError(t, err)
				require.Equal(t, wantCommission, before.NetCommissionQuota)

				const callback = "promotion_refund_evidence_outage"
				if tc.quotaWrite {
					require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
						if tx.Statement.Table == taskTable {
							tx.AddError(errors.New("task quota write unavailable"))
						}
					}))
					t.Cleanup(func() { require.NoError(t, db.Callback().Update().Remove(callback)) })
				} else {
					require.NoError(t, db.Callback().Create().Before("gorm:create").Register(callback, func(tx *gorm.DB) {
						if tx.Statement.Table == "promo_service_promotion_star_wallet_receipts" {
							tx.AddError(errors.New("receipt store unavailable"))
						}
					}))
					t.Cleanup(func() { require.NoError(t, db.Callback().Create().Remove(callback)) })
				}

				if task != nil && !tc.independent {
					// Exercise the polling owner's completion callback after refund,
					// which must not turn missing evidence into an ignored event.
					finalizeTerminalTask(ctx, &mockAdaptor{}, task, &relaycommon.TaskInfo{Status: model.TaskStatusFailure})
				} else if task != nil {
					require.True(t, RefundTaskQuota(ctx, task, "Refund despite unavailable evidence"))
				} else {
					require.True(t, RefundMidjourneyQuota(ctx, mj, "Refund despite unavailable evidence"))
				}
				refundKey, phase := key, model.PromotionStarFundingCompletion
				if tc.independent {
					refundKey, phase = key+":refund", model.PromotionStarFundingRefund
				}
				event, err := model.GetPromotionStarEvent(refundKey)
				require.NoError(t, err)
				assert.Equal(t, model.PromotionStarEventReview, event.State, "an accepted wallet refund is not proof of complete funding")
				assert.Equal(t, "500", event.Quota, "retain unresolved funding facts for reconciliation")
				assert.Greater(t, event.FundingInvalidAtMS, int64(0))
				var capture model.PromotionStarFundingCapture
				require.NoError(t, db.Where("event_id = ? AND phase = ?", event.ID, phase).First(&capture).Error)
				assert.Zero(t, capture.SealedAtMS)
				assert.False(t, capture.Successful)
				assert.True(t, capture.Invalid)
				var receipts []model.PromotionStarWalletReceipt
				require.NoError(t, db.Where("capture_id = ?", capture.ID).Find(&receipts).Error)
				if tc.quotaWrite {
					require.Len(t, receipts, 1, "the wallet credit committed even though task clearing failed")
					assert.Equal(t, "500", receipts[0].Delta)
				} else {
					assert.Empty(t, receipts, "no receipt may be invented after a receipt-store failure")
				}

				wantStoredQuota := 0
				if tc.quotaWrite {
					wantStoredQuota = 500
				}
				if task != nil {
					assert.Zero(t, task.Quota)
					var stored model.Task
					require.NoError(t, db.First(&stored, task.ID).Error)
					assert.Equal(t, wantStoredQuota, stored.Quota)
					require.True(t, RefundTaskQuota(ctx, task, "Repeated refund is a no-op"))
				} else {
					assert.Zero(t, mj.Quota)
					var stored model.Midjourney
					require.NoError(t, db.First(&stored, mj.Id).Error)
					assert.Equal(t, wantStoredQuota, stored.Quota)
					require.True(t, RefundMidjourneyQuota(ctx, mj, "Repeated refund is a no-op"))
				}
				require.NoError(t, model.ProcessPromotionStarAutoReviews(100))
				require.NoError(t, model.ProcessPromotionStarEvents(100))
				event, err = model.GetPromotionStarEvent(refundKey)
				require.NoError(t, err)
				assert.Equal(t, model.PromotionStarEventReview, event.State)
				assert.Zero(t, event.AutoReviewedAtMS)
				after, err := model.GetPromotionStarSummary(promoter.Id, model.PromotionStarQuery{})
				require.NoError(t, err)
				assert.Equal(t, wantCommission, after.NetCommissionQuota, "unproven refunds must not release a commission reversal")
				assert.Equal(t, "0", after.RefundQuota)
				if tc.independent {
					original, err := model.GetPromotionStarEvent(key)
					require.NoError(t, err)
					assert.Equal(t, model.PromotionStarEventProcessed, original.State)
					assert.Equal(t, "500", original.Quota)
					assert.Equal(t, "0", original.RefundedQuota)
					assert.Equal(t, "0", original.ReversedCommissionQuota)
				}
				wallet, err := model.GetUserQuota(invitee.Id, true)
				require.NoError(t, err)
				assert.Equal(t, 10000, wallet, "evidence failure must neither undo nor repeat the wallet credit")
				require.NoError(t, db.First(&token, token.Id).Error)
				assert.Equal(t, 1000, token.RemainQuota)
				assert.Zero(t, token.UsedQuota)
				require.NoError(t, db.First(&invitee, invitee.Id).Error)
				assert.Zero(t, invitee.UsedQuota)
				assert.Equal(t, 1, invitee.RequestCount)
				require.NoError(t, db.First(&channel, channel.Id).Error)
				assert.Zero(t, channel.UsedQuota)
				var logs []model.Log
				require.NoError(t, db.Where("type = ?", model.LogTypeRefund).Find(&logs).Error)
				require.Len(t, logs, 1)
				assert.Equal(t, 500, logs[0].Quota)
				assert.Equal(t, token.Id, logs[0].TokenId)
				assert.Equal(t, channel.Id, logs[0].ChannelId)
			})
		}
	}
}

func TestPromotionStarAsyncRefundSealsOnlyAfterActualWalletCredit(t *testing.T) {
	db, promoter, invitee := promotionStarBillingTestDB(t)
	require.NoError(t, db.Create(&model.PromotionStarAutoPolicy{UserID: promoter.Id, Enabled: true, Version: 1, EffectiveAtMS: time.Now().UnixMilli()}).Error)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	token := &model.Token{UserId: invitee.Id, Key: "promotion-async-refund", Status: common.TokenStatusEnabled, RemainQuota: 1000}
	require.NoError(t, db.Create(token).Error)
	info := &relaycommon.RelayInfo{UserId: invitee.Id, TokenId: token.Id, TokenKey: token.Key, RequestId: "async-refund-trace", ForcePreConsume: true, UserSetting: dto.UserSetting{BillingPreference: "wallet_only"}}
	require.Nil(t, PreConsumeBilling(ctx, 500, info))
	event, err := model.GetPromotionStarEvent("request:async-refund-trace")
	require.NoError(t, err)
	creditStarted := make(chan struct{}, 1)
	releaseCredit := make(chan struct{})
	refundFinished := make(chan struct{}, 1)
	const beforeCallback = "promotion_async_credit_barrier"
	const afterCallback = "promotion_async_refund_finished"
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register(beforeCallback, func(tx *gorm.DB) {
		if tx.Statement.Table == "promo_service_users" {
			creditStarted <- struct{}{}
			<-releaseCredit
		}
	}))
	require.NoError(t, db.Callback().Update().After("gorm:commit_or_rollback_transaction").Register(afterCallback, func(tx *gorm.DB) {
		if tx.Statement.Table == "promo_service_tokens" && tx.Error == nil {
			refundFinished <- struct{}{}
		}
	}))
	t.Cleanup(func() {
		require.NoError(t, db.Callback().Update().Remove(beforeCallback))
		require.NoError(t, db.Callback().Update().Remove(afterCallback))
	})
	info.Billing.Refund(ctx)
	info.Billing.Refund(ctx)
	select {
	case <-creditStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("asynchronous wallet credit did not start")
	}
	var capture model.PromotionStarFundingCapture
	err = db.Where("event_id = ?", event.ID).First(&capture).Error
	if err == nil {
		assert.Zero(t, capture.SealedAtMS, "Refund returning is not a wallet completion barrier")
		assert.False(t, capture.Successful)
	}
	close(releaseCredit)
	select {
	case <-refundFinished:
	case <-time.After(5 * time.Second):
		t.Fatal("asynchronous refund did not finish")
	}
	require.NoError(t, err)
	require.NoError(t, db.Where("event_id = ?", event.ID).First(&capture).Error)
	assert.True(t, capture.Successful)
	assert.Greater(t, capture.SealedAtMS, int64(0))
	assert.Equal(t, "0", capture.FinalQuota)
	var receipts []model.PromotionStarWalletReceipt
	require.NoError(t, db.Where("event_id = ?", event.ID).Find(&receipts).Error)
	require.Len(t, receipts, 2)
	assert.ElementsMatch(t, []string{"-500", "500"}, []string{receipts[0].Delta, receipts[1].Delta})
	wallet, err := model.GetUserQuota(invitee.Id, true)
	require.NoError(t, err)
	assert.Equal(t, 10000, wallet)
}

func TestPromotionStarLegacySettlementCannotCertifyUnknownPreconsumption(t *testing.T) {
	for _, preConsumed := range []int{0, 500} {
		t.Run(fmt.Sprintf("pre_consumed=%d", preConsumed), func(t *testing.T) {
			db, promoter, invitee := promotionStarBillingTestDB(t)
			require.NoError(t, db.Create(&model.PromotionStarAutoPolicy{UserID: promoter.Id, Enabled: true, Version: 1, EffectiveAtMS: time.Now().UnixMilli()}).Error)
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
			info := &relaycommon.RelayInfo{UserId: invitee.Id, RequestId: "legacy-receipt", FinalPreConsumedQuota: preConsumed, IsPlayground: true}
			require.NoError(t, SettleBilling(ctx, info, 800))
			event, err := model.GetPromotionStarEvent("request:legacy-receipt")
			require.NoError(t, err)
			if preConsumed == 0 {
				assert.Zero(t, event.FundingInvalidAtMS)
				var capture model.PromotionStarFundingCapture
				require.NoError(t, db.Where("event_id = ?", event.ID).First(&capture).Error)
				assert.True(t, capture.Successful)
				assert.Equal(t, "800", capture.FinalQuota)
			} else {
				assert.Greater(t, event.FundingInvalidAtMS, int64(0), "a delta receipt cannot prove an unobserved earlier debit")
				assert.Equal(t, model.PromotionStarEventReview, event.State)
			}
			wallet, err := model.GetUserQuota(invitee.Id, true)
			require.NoError(t, err)
			assert.Equal(t, 10000-(800-preConsumed), wallet)
		})
	}
}

func TestPromotionStarMidjourneyReceiptsProveReservationAndIndependentRefund(t *testing.T) {
	db, promoter, invitee := promotionStarBillingTestDB(t)
	require.NoError(t, db.Create(&model.PromotionStarAutoPolicy{UserID: promoter.Id, Enabled: true, Version: 1, EffectiveAtMS: time.Now().UnixMilli()}).Error)
	task := &model.Midjourney{UserId: invitee.Id, MjId: "mj-wallet-receipts", Quota: 500, Status: "IN_PROGRESS"}
	require.NoError(t, db.Create(task).Error)
	funded, err := SettleMidjourneyTaskBilling(&relaycommon.RelayInfo{UserId: invitee.Id, IsPlayground: true}, task, true)
	require.NoError(t, err)
	require.True(t, funded)
	key := fmt.Sprintf("midjourney:%d", task.Id)
	event, err := model.GetPromotionStarEvent(key)
	require.NoError(t, err)
	var reservation model.PromotionStarFundingCapture
	require.NoError(t, db.Where("event_id = ? AND phase = ?", event.ID, model.PromotionStarFundingReservation).First(&reservation).Error)
	assert.True(t, reservation.Successful)
	assert.Equal(t, "500", reservation.FinalQuota)
	task.Status = "SUCCESS"
	require.NoError(t, task.Update())
	RecordPromotionStarMidjourneyCompletion(task)
	var completion model.PromotionStarFundingCapture
	require.NoError(t, db.Where("event_id = ? AND phase = ?", event.ID, model.PromotionStarFundingCompletion).First(&completion).Error)
	assert.True(t, completion.Successful)
	assert.Zero(t, completion.OperationCount)
	assert.Equal(t, "500", completion.FinalQuota)
	require.True(t, RefundMidjourneyQuota(context.Background(), task, "Refund legacy task"))
	refund, err := model.GetPromotionStarEvent(key + ":refund")
	require.NoError(t, err)
	var refundCapture model.PromotionStarFundingCapture
	require.NoError(t, db.Where("event_id = ?", refund.ID).First(&refundCapture).Error)
	assert.True(t, refundCapture.Successful)
	assert.Equal(t, model.PromotionStarFundingRefund, refundCapture.Phase)
	assert.Equal(t, "500", refundCapture.FinalQuota)
	wallet, err := model.GetUserQuota(invitee.Id, true)
	require.NoError(t, err)
	assert.Equal(t, 10000, wallet)
}

func TestPromotionStarTaskQuotaWriteFailureNeverSealsTerminalFunding(t *testing.T) {
	db, promoter, invitee := promotionStarBillingTestDB(t)
	require.NoError(t, db.Create(&model.PromotionStarAutoPolicy{UserID: promoter.Id, Enabled: true, Version: 1, EffectiveAtMS: time.Now().UnixMilli()}).Error)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/v1/videos", nil)
	info := &relaycommon.RelayInfo{UserId: invitee.Id, RequestId: "quota-write-failure", IsPlayground: true, ForcePreConsume: true, UserSetting: dto.UserSetting{BillingPreference: "wallet_only"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{PublicTaskID: "quota-write-failure"}}
	require.Nil(t, PreConsumeBilling(ctx, 500, info))
	common.BatchUpdateEnabled = true
	require.NoError(t, SettleBilling(ctx, info, 500))
	common.BatchUpdateEnabled = false
	task := &model.Task{TaskID: "quota-write-failure", UserId: invitee.Id, Quota: 500, Status: model.TaskStatusSuccess, PrivateData: model.TaskPrivateData{BillingSource: BillingSourceWallet}}
	require.NoError(t, db.Create(task).Error)
	const callback = "promotion_task_quota_write_outage"
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table == "promo_service_tasks" {
			tx.AddError(errors.New("task quota write unavailable"))
		}
	}))
	t.Cleanup(func() { require.NoError(t, db.Callback().Update().Remove(callback)) })
	finalizeTerminalTask(ctx, &mockAdaptor{adjustReturn: 800}, task, &relaycommon.TaskInfo{Status: model.TaskStatusSuccess})
	wallet, err := model.GetUserQuota(invitee.Id, true)
	require.NoError(t, err)
	assert.Equal(t, 9200, wallet, "the accepted debit is neither undone nor retried")
	var stored model.Task
	require.NoError(t, db.First(&stored, task.ID).Error)
	assert.Equal(t, 500, stored.Quota)
	event, err := model.GetPromotionStarEvent("task:quota-write-failure")
	require.NoError(t, err)
	assert.Equal(t, "800", event.Quota, "preserve observed final facts for manual reconciliation")
	assert.Greater(t, event.FundingInvalidAtMS, int64(0))
	var completion model.PromotionStarFundingCapture
	require.NoError(t, db.Where("event_id = ? AND phase = ?", event.ID, model.PromotionStarFundingCompletion).First(&completion).Error)
	assert.Zero(t, completion.SealedAtMS)
	assert.True(t, completion.Invalid)
	require.NoError(t, model.ProcessPromotionStarAutoReviews(100))
	event, err = model.GetPromotionStarEvent(event.EventKey)
	require.NoError(t, err)
	assert.Equal(t, model.PromotionStarEventReview, event.State)
	assert.Zero(t, event.AutoReviewedAtMS)
}

func TestPromotionStarTokenSettlementFailureDoesNotEraseWalletProof(t *testing.T) {
	db, promoter, invitee := promotionStarBillingTestDB(t)
	require.NoError(t, db.Create(&model.PromotionStarAutoPolicy{UserID: promoter.Id, Enabled: true, Version: 1, EffectiveAtMS: time.Now().UnixMilli()}).Error)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/v1/videos", nil)
	token := &model.Token{UserId: invitee.Id, Key: "promotion-token-settle-failure", Status: common.TokenStatusEnabled, RemainQuota: 1000}
	require.NoError(t, db.Create(token).Error)
	info := &relaycommon.RelayInfo{UserId: invitee.Id, TokenId: token.Id, TokenKey: token.Key, RequestId: "token-settle-failure", ForcePreConsume: true, UserSetting: dto.UserSetting{BillingPreference: "wallet_only"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{PublicTaskID: "token-settle-failure"}}
	require.Nil(t, PreConsumeBilling(ctx, 500, info))
	const callback = "promotion_token_settlement_outage"
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table == "promo_service_tokens" {
			tx.AddError(errors.New("token adjustment unavailable"))
		}
	}))
	t.Cleanup(func() { require.NoError(t, db.Callback().Update().Remove(callback)) })
	require.Error(t, SettleBilling(ctx, info, 800))
	assert.False(t, info.Billing.NeedsRefund())
	info.Billing.Refund(ctx)
	task := &model.Task{TaskID: "token-settle-failure", UserId: invitee.Id, Quota: 800, Status: model.TaskStatusSuccess, PrivateData: model.TaskPrivateData{BillingSource: BillingSourceWallet, TokenId: token.Id}}
	require.NoError(t, db.Create(task).Error)
	RecordPromotionStarImmediateTaskCompletion(info, task)
	RecordPromotionStarImmediateTaskCompletion(info, task)
	event, err := model.GetPromotionStarEvent("task:token-settle-failure")
	require.NoError(t, err)
	assert.Zero(t, event.FundingInvalidAtMS)
	var captures []model.PromotionStarFundingCapture
	require.NoError(t, db.Where("event_id = ?", event.ID).Find(&captures).Error)
	require.Len(t, captures, 2)
	for _, capture := range captures {
		assert.True(t, capture.Successful)
		assert.Greater(t, capture.SealedAtMS, int64(0))
		assert.Equal(t, "800", capture.FinalQuota)
	}
	wallet, err := model.GetUserQuota(invitee.Id, true)
	require.NoError(t, err)
	assert.Equal(t, 9200, wallet)
}

// The configured DSNs must point at isolated test databases. Each dialect runs
// the real reservation, settlement and log paths with the same billing cases.
func TestFixedPriceBillingDatabaseMatrix(t *testing.T) {
	for _, dialect := range []struct {
		name   common.DatabaseType
		env    string
		logEnv string
	}{
		{common.DatabaseTypeSQLite, "", ""},
		{common.DatabaseTypeMySQL, "TEST_FIXED_MYSQL_DSN", "TEST_FIXED_MYSQL_LOG_DSN"},
		{common.DatabaseTypePostgreSQL, "TEST_FIXED_POSTGRES_DSN", "TEST_FIXED_POSTGRES_LOG_DSN"},
	} {
		t.Run(string(dialect.name), func(t *testing.T) {
			var driver gorm.Dialector = sqlite.Open(":memory:")
			if dialect.env != "" {
				dsn := os.Getenv(dialect.env)
				if dsn == "" {
					t.Skip(dialect.env + " is not configured")
				}
				if dialect.name == common.DatabaseTypeMySQL {
					driver = mysql.Open(dsn)
				} else {
					driver = postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true})
				}
			}
			db, err := gorm.Open(driver, &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
			logDB := db
			if logDSN := os.Getenv(dialect.logEnv); logDSN != "" || dialect.name == common.DatabaseTypeSQLite {
				var logDriver gorm.Dialector = sqlite.Open(":memory:")
				if dialect.name == common.DatabaseTypeMySQL {
					logDriver = mysql.Open(logDSN)
				} else if dialect.name == common.DatabaseTypePostgreSQL {
					logDriver = postgres.New(postgres.Config{DSN: logDSN, PreferSimpleProtocol: true})
				}
				logDB, err = gorm.Open(logDriver, &gorm.Config{})
				require.NoError(t, err)
				logSQL, err := logDB.DB()
				require.NoError(t, err)
				logSQL.SetMaxOpenConns(1)
				t.Cleanup(func() { require.NoError(t, logSQL.Close()) })
			}
			oldDB, oldLogDB := model.DB, model.LOG_DB
			oldMainType, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
			model.DB, model.LOG_DB = db, logDB
			common.SetDatabaseTypes(dialect.name, dialect.name)
			t.Cleanup(func() { model.DB, model.LOG_DB = oldDB, oldLogDB; common.SetDatabaseTypes(oldMainType, oldLogType) })
			require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.Channel{}))
			require.NoError(t, logDB.AutoMigrate(&model.Log{}))
			versionQuery := "select version()"
			if dialect.name == common.DatabaseTypeSQLite {
				versionQuery = "select sqlite_version()"
			}
			var version string
			require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
			t.Logf("database: %s", version)
			runFixedPriceAccountingCases(t, db, logDB)
		})
	}
}

func runFixedPriceAccountingCases(t *testing.T, db, logDB *gorm.DB) {
	t.Helper()
	const mixed = `len <= 32000 ? tier("short", fixed(0.01)) : tier("long", p * 2)`
	const flat = `tier("request", fixed(0.01))`
	const startingQuota = 2_000_000
	const imageExpression = `tier("standard", p * 5 + cr * 1.25 + img * 8 + img_cr * 2 + c * 30)`
	imageUsage := &dto.Usage{PromptTokens: 1000, CompletionTokens: 100, TotalTokens: 1100,
		PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 300, ImageTokens: 600, CachedTokensDetails: &dto.CachedTokenDetails{ImageTokens: common.GetPointer(200)}}}
	operation_setting.SetToolPriceForTest("fixed_billing_tool", 4)
	t.Cleanup(func() { operation_setting.DeleteToolPriceForTest("fixed_billing_tool") })
	for index, tc := range []struct {
		name, expression                          string
		estimate                                  int
		usage                                     *dto.Usage
		audio, stream, refund, insufficient, tool bool
		realtime, reserveInsufficient             bool
		wallet, outboundImages, retryReservation  int
		groupRatio                                float64
		want                                      int
		unit                                      billingexpr.BillingUnit
		requestedImages, actualImages             int
	}{
		{name: "missing usage charges once", expression: flat, want: 5000, unit: billingexpr.BillingUnitRequest},
		{name: "zero usage charges once", expression: flat, usage: &dto.Usage{}, want: 5000, unit: billingexpr.BillingUnitRequest},
		{name: "stream charges once", expression: flat, stream: true, usage: &dto.Usage{PromptTokens: 100, CompletionTokens: 20, TotalTokens: 120}, want: 5000, unit: billingexpr.BillingUnitRequest},
		{name: "audio zero usage charges once", expression: flat, audio: true, usage: &dto.Usage{}, want: 5000, unit: billingexpr.BillingUnitRequest},
		{name: "audio missing usage charges once", expression: flat, audio: true, want: 5000, unit: billingexpr.BillingUnitRequest},
		{name: "token reservation refunds to fixed price", expression: mixed, estimate: 50000, usage: &dto.Usage{PromptTokens: 100, TotalTokens: 100}, want: 5000, unit: billingexpr.BillingUnitRequest},
		{name: "fixed reservation settles token fallback", expression: mixed, estimate: 100, usage: &dto.Usage{PromptTokens: 50000, TotalTokens: 50000}, want: 50000, unit: billingexpr.BillingUnitToken},
		{name: "missing usage uses estimated token fallback", expression: mixed, estimate: 50000, want: 50000, unit: billingexpr.BillingUnitToken},
		{name: "evaluation error retains fixed reservation metadata", expression: `p == 50 ? tier("error", param("missing") * p + img_cr * 2) : tier("request", fixed(0.01))`, estimate: 100, usage: &dto.Usage{PromptTokens: 50, TotalTokens: 50}, want: 5000, unit: billingexpr.BillingUnitRequest},
		{name: "explicit zero remains free", expression: `tier("free", fixed(0))`, usage: &dto.Usage{PromptTokens: 100, TotalTokens: 100}, unit: billingexpr.BillingUnitRequest},
		{name: "multipliers and separate tool surcharge", expression: flat + ` * (param("fast") == true ? 2 : 1)`, groupRatio: 1.5, tool: true, want: 18000, unit: billingexpr.BillingUnitRequest},
		{name: "failed request refunds exactly once", expression: flat, refund: true},
		{name: "insufficient wallet never reserves tokens", expression: flat, insufficient: true},
		{name: "image cache stream settles usage and refunds unused reservation", expression: imageExpression, estimate: 10000, usage: imageUsage, stream: true, want: 4113, unit: billingexpr.BillingUnitToken},
		{name: "audio settlement records image cache billing inputs", expression: imageExpression, estimate: 10000, usage: imageUsage, audio: true, want: 4113, unit: billingexpr.BillingUnitToken},
		{name: "realtime records actual expression inputs", expression: imageExpression, estimate: 10000, usage: imageUsage, realtime: true, want: 4000, unit: billingexpr.BillingUnitToken},
		{name: "image cache insufficient wallet never reserves tokens", expression: imageExpression, estimate: 10000, insufficient: true},
		{name: "image quantity refunds missing images", expression: `tier("image", fixed(0.04)) * image_count`, requestedImages: 3, actualImages: 2, want: 40000, unit: billingexpr.BillingUnitRequest},
		{name: "image quantity keeps request when actual missing", expression: `tier("image", fixed(0.04)) * image_count`, requestedImages: 3, want: 60000, unit: billingexpr.BillingUnitRequest},
		{name: "image quantity zero price stays free", expression: `tier("image", fixed(0)) * image_count`, requestedImages: 3, actualImages: 2, unit: billingexpr.BillingUnitRequest},
		{name: "image quantity failure refunds reservation", expression: `tier("image", fixed(0.04)) * image_count`, requestedImages: 3, refund: true},
		{name: "image quantity exceeds one-image wallet before submission", expression: `tier("image", fixed(0.04)) * image_count`, requestedImages: 4, wallet: 20000, insufficient: true},
		{name: "image override reserves extra quantity", expression: `tier("image", fixed(0.04)) * image_count`, requestedImages: 1, outboundImages: 4, want: 80000, unit: billingexpr.BillingUnitRequest},
		{name: "image override cannot exceed remaining wallet", expression: `tier("image", fixed(0.04)) * image_count`, requestedImages: 1, outboundImages: 4, wallet: 40000, reserveInsufficient: true, refund: true},
		{name: "task retry holds a pricier channel and refunds all of it", expression: flat, retryReservation: 40000, refund: true},
		{name: "task retry cannot exceed remaining wallet", expression: flat, retryReservation: 40000, wallet: 20000, reserveInsufficient: true, refund: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			quota := startingQuota
			if tc.insufficient {
				quota = 1
			}
			if tc.wallet > 0 {
				quota = tc.wallet
			}
			user := model.User{Username: fmt.Sprintf("fixed_billing_%d", index), Quota: quota, Status: common.UserStatusEnabled}
			require.NoError(t, db.Create(&user).Error)
			token := model.Token{UserId: user.Id, Key: fmt.Sprintf("fixed-billing-test-%d", index), Name: "fixed-billing", RemainQuota: startingQuota, Status: common.TokenStatusEnabled}
			require.NoError(t, db.Create(&token).Error)
			channel := model.Channel{Name: "fixed-billing", Key: "unused", Status: common.ChannelStatusEnabled}
			require.NoError(t, db.Create(&channel).Error)
			t.Cleanup(func() {
				require.NoError(t, logDB.Where("user_id = ?", user.Id).Delete(&model.Log{}).Error)
				require.NoError(t, db.Unscoped().Delete(&token).Error)
				require.NoError(t, db.Unscoped().Delete(&user).Error)
				require.NoError(t, db.Unscoped().Delete(&channel).Error)
			})
			group := tc.groupRatio
			if group == 0 {
				group = 1
			}
			request := &billingexpr.RequestInput{Body: []byte(`{"fast":true}`)}
			if tc.requestedImages > 0 {
				request.ImageCount = &tc.requestedImages
			}
			cost, trace, err := billingexpr.RunExprWithRequest(tc.expression, billingexpr.TokenParams{P: float64(tc.estimate), Len: float64(tc.estimate)}, *request)
			require.NoError(t, err)
			reservation, err := billingexpr.QuotaRoundStrict(cost / 1_000_000 * common.QuotaPerUnit * group)
			require.NoError(t, err)
			snapshot := &billingexpr.BillingSnapshot{BillingMode: "tiered_expr", ExprString: tc.expression, ExprHash: billingexpr.ExprHashString(tc.expression), QuotaPerUnit: common.QuotaPerUnit, GroupRatio: group, EstimatedTier: trace.MatchedTier, EstimatedBillingUnit: trace.BillingUnit, EstimatedFixedPrice: trace.FixedPrice, EstimatedQuotaAfterGroup: reservation}
			snapshot.EstimatedImageCount = trace.ImageCount
			info := &relaycommon.RelayInfo{UserId: user.Id, TokenId: token.Id, TokenKey: token.Key, ChannelMeta: &relaycommon.ChannelMeta{ChannelId: channel.Id}, OriginModelName: "fixed-test", UsingGroup: "default", UserGroup: "default", UserSetting: dto.UserSetting{BillingPreference: "wallet_only"}, ForcePreConsume: true, StartTime: time.Now(), IsStream: tc.stream, RelayFormat: types.RelayFormatOpenAI, PriceData: hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: group}}, TieredBillingSnapshot: snapshot, BillingRequestInput: request}
			info.SetEstimatePromptTokens(tc.estimate)
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
			if tc.expression == imageExpression {
				ctx.Request.URL.Path = "/v1/images/generations"
				info.RelayMode = relayconstant.RelayModeImagesGenerations
			}
			apiErr := PreConsumeBilling(ctx, reservation, info)
			if tc.insufficient {
				require.NotNil(t, apiErr)
				assert.Equal(t, types.ErrorCodeInsufficientUserQuota, apiErr.GetErrorCode())
			} else {
				require.Nil(t, apiErr)
				held, err := model.GetUserQuota(user.Id, true)
				require.NoError(t, err)
				assert.Equal(t, quota-reservation, held)
				if tc.outboundImages > 0 {
					reserveErr := PrepareImageBillingForRequest(ctx, info, tc.outboundImages)
					if tc.reserveInsufficient {
						require.NotNil(t, reserveErr)
						assert.Equal(t, types.ErrorCodeInsufficientUserQuota, reserveErr.GetErrorCode())
						assert.Equal(t, reservation, info.Billing.GetPreConsumedQuota())
					} else {
						require.Nil(t, reserveErr)
						assert.Equal(t, tc.want, info.Billing.GetPreConsumedQuota())
					}
				}
				if tc.retryReservation > 0 {
					retryErr := PreConsumeBilling(ctx, tc.retryReservation, info)
					if tc.reserveInsufficient {
						require.NotNil(t, retryErr)
						assert.Equal(t, types.ErrorCodeInsufficientUserQuota, retryErr.GetErrorCode())
						assert.Equal(t, reservation, info.Billing.GetPreConsumedQuota())
					} else {
						require.Nil(t, retryErr)
						assert.Equal(t, tc.retryReservation, info.Billing.GetPreConsumedQuota())
					}
				}
				if tc.refund {
					refunded := make(chan struct{}, 1)
					const callback = "fixed_billing_refund_observed"
					require.NoError(t, db.Callback().Update().After("gorm:commit_or_rollback_transaction").Register(callback, func(tx *gorm.DB) {
						if tx.Statement.Table == "tokens" && tx.Error == nil {
							select {
							case refunded <- struct{}{}:
							default:
							}
						}
					}))
					t.Cleanup(func() { require.NoError(t, db.Callback().Update().Remove(callback)) })
					info.Billing.Refund(ctx)
					info.Billing.Refund(ctx)
					select {
					case <-refunded:
					case <-time.After(5 * time.Second):
						t.Fatal("refund did not finish")
					}
				} else {
					info.UpdateImageCount(int64(tc.actualImages))
					if tc.tool {
						info.ResponsesUsageInfo = &relaycommon.ResponsesUsageInfo{BuiltInTools: map[string]*relaycommon.BuildInToolInfo{"fixed_billing_tool": {CallCount: 1}}}
					}
					if tc.realtime {
						PostWssConsumeQuota(ctx, info, info.OriginModelName, &dto.RealtimeUsage{
							InputTokens: tc.usage.PromptTokens, OutputTokens: tc.usage.CompletionTokens, TotalTokens: tc.usage.TotalTokens,
						}, nil)
					} else if tc.audio {
						PostAudioConsumeQuota(ctx, info, tc.usage, nil)
					} else {
						PostTextConsumeQuota(ctx, info, tc.usage, nil)
					}
					require.NoError(t, info.Billing.Settle(tc.want), "a repeated settlement must not charge again")
					var log model.Log
					require.NoError(t, logDB.Where("user_id = ?", user.Id).Take(&log).Error)
					assert.Equal(t, tc.want, log.Quota)
					assert.Equal(t, tc.stream, log.IsStream)
					assert.NotContains(t, log.Content, "nothing was charged")
					var other map[string]any
					require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
					assert.Equal(t, string(tc.unit), other["billing_unit"])
					if tc.requestedImages > 0 {
						count := tc.actualImages
						if count == 0 {
							count = tc.requestedImages
							if tc.outboundImages > 0 {
								count = tc.outboundImages
							}
						}
						assert.Equal(t, float64(count), other["image_count"])
						assert.Equal(t, tc.requestedImages, *request.ImageCount, "actual count must not mutate the frozen request")
					}
					if tc.expression == imageExpression {
						billable, ok := other["billing_tokens"].(map[string]any)
						require.True(t, ok)
						if tc.realtime {
							assert.Equal(t, float64(0), other["image_cache_tokens"])
							assert.Equal(t, float64(1000), billable["p"])
							assert.Equal(t, float64(0), billable["cr"])
							assert.Equal(t, float64(0), billable["img"])
						} else {
							if !tc.audio {
								assert.Equal(t, float64(300), other["cache_tokens"])
							}
							assert.Equal(t, float64(200), other["image_cache_tokens"])
							assert.Equal(t, float64(300), billable["p"])
							assert.Equal(t, float64(100), billable["cr"])
							assert.Equal(t, float64(400), billable["img"])
						}
					} else {
						assert.NotContains(t, other, "billing_tokens")
						assert.NotContains(t, other, "image_cache_tokens")
					}
					if tc.unit == billingexpr.BillingUnitRequest {
						assert.Contains(t, other, "fixed_price")
					} else {
						assert.NotContains(t, other, "fixed_price")
					}
				}
			}
			require.NoError(t, db.First(&user, user.Id).Error)
			require.NoError(t, db.First(&token, token.Id).Error)
			assert.Equal(t, quota-tc.want, user.Quota)
			assert.Equal(t, startingQuota-tc.want, token.RemainQuota)
			assert.Equal(t, tc.want, user.UsedQuota)
			assert.Equal(t, tc.want, token.UsedQuota)
			if !tc.refund && !tc.insufficient {
				assert.Equal(t, 1, user.RequestCount)
			}
		})
	}
}

func TestCalculateTextQuotaSummaryUnifiedForClaudeSemantic(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	usage := &dto.Usage{
		PromptTokens:     1000,
		CompletionTokens: 200,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens:         100,
			CachedCreationTokens: 50,
		},
		ClaudeCacheCreation5mTokens: 10,
		ClaudeCacheCreation1hTokens: 20,
	}

	priceData := hosttypes.PriceData{
		ModelRatio:           1,
		CompletionRatio:      2,
		CacheRatio:           0.1,
		CacheCreationRatio:   1.25,
		CacheCreation5mRatio: 1.25,
		CacheCreation1hRatio: 2,
		GroupRatioInfo: hosttypes.GroupRatioInfo{
			GroupRatio: 1,
		},
	}

	chatRelayInfo := &relaycommon.RelayInfo{
		RelayFormat:             types.RelayFormatOpenAI,
		FinalRequestRelayFormat: types.RelayFormatClaude,
		OriginModelName:         "claude-3-7-sonnet",
		PriceData:               priceData,
		StartTime:               time.Now(),
	}
	messageRelayInfo := &relaycommon.RelayInfo{
		RelayFormat:             types.RelayFormatClaude,
		FinalRequestRelayFormat: types.RelayFormatClaude,
		OriginModelName:         "claude-3-7-sonnet",
		PriceData:               priceData,
		StartTime:               time.Now(),
	}

	chatSummary := calculateTextQuotaSummary(ctx, chatRelayInfo, usage)
	messageSummary := calculateTextQuotaSummary(ctx, messageRelayInfo, usage)

	require.Equal(t, messageSummary.Quota, chatSummary.Quota)
	require.Equal(t, messageSummary.CacheCreationTokens5m, chatSummary.CacheCreationTokens5m)
	require.Equal(t, messageSummary.CacheCreationTokens1h, chatSummary.CacheCreationTokens1h)
	require.True(t, chatSummary.IsClaudeUsageSemantic)
	require.Equal(t, 1488, chatSummary.Quota)
}

func TestCalculateTextQuotaSummaryUsesSplitClaudeCacheCreationRatios(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	relayInfo := &relaycommon.RelayInfo{
		RelayFormat:             types.RelayFormatOpenAI,
		FinalRequestRelayFormat: types.RelayFormatClaude,
		OriginModelName:         "claude-3-7-sonnet",
		PriceData: hosttypes.PriceData{
			ModelRatio:           1,
			CompletionRatio:      1,
			CacheRatio:           0,
			CacheCreationRatio:   1,
			CacheCreation5mRatio: 2,
			CacheCreation1hRatio: 3,
			GroupRatioInfo: hosttypes.GroupRatioInfo{
				GroupRatio: 1,
			},
		},
		StartTime: time.Now(),
	}

	usage := &dto.Usage{
		PromptTokens:     100,
		CompletionTokens: 0,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedCreationTokens: 10,
		},
		ClaudeCacheCreation5mTokens: 2,
		ClaudeCacheCreation1hTokens: 3,
	}

	summary := calculateTextQuotaSummary(ctx, relayInfo, usage)

	// 100 + remaining(5)*1 + 2*2 + 3*3 = 118
	require.Equal(t, 118, summary.Quota)
}

func TestCalculateTextQuotaSummaryUsesAnthropicUsageSemanticFromUpstreamUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	relayInfo := &relaycommon.RelayInfo{
		RelayFormat:     types.RelayFormatOpenAI,
		OriginModelName: "claude-3-7-sonnet",
		PriceData: hosttypes.PriceData{
			ModelRatio:           1,
			CompletionRatio:      2,
			CacheRatio:           0.1,
			CacheCreationRatio:   1.25,
			CacheCreation5mRatio: 1.25,
			CacheCreation1hRatio: 2,
			GroupRatioInfo: hosttypes.GroupRatioInfo{
				GroupRatio: 1,
			},
		},
		StartTime: time.Now(),
	}

	usage := &dto.Usage{
		PromptTokens:     1000,
		CompletionTokens: 200,
		UsageSemantic:    "anthropic",
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens:         100,
			CachedCreationTokens: 50,
		},
		ClaudeCacheCreation5mTokens: 10,
		ClaudeCacheCreation1hTokens: 20,
	}

	summary := calculateTextQuotaSummary(ctx, relayInfo, usage)

	require.True(t, summary.IsClaudeUsageSemantic)
	require.Equal(t, "anthropic", summary.UsageSemantic)
	require.Equal(t, 1488, summary.Quota)
}

func TestCalculateTextQuotaSummaryUsesClaudeBillingUsageBeforeTopLevelUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	relayInfo := &relaycommon.RelayInfo{
		RelayFormat:     types.RelayFormatOpenAI,
		OriginModelName: "claude-3-7-sonnet",
		PriceData: hosttypes.PriceData{
			ModelRatio:           1,
			CompletionRatio:      2,
			CacheRatio:           0.1,
			CacheCreationRatio:   1.25,
			CacheCreation5mRatio: 1.25,
			CacheCreation1hRatio: 2,
			GroupRatioInfo:       hosttypes.GroupRatioInfo{GroupRatio: 1},
		},
		StartTime: time.Now(),
	}

	usage := &dto.Usage{
		PromptTokens:     999,
		CompletionTokens: 999,
		TotalTokens:      1998,
		BillingUsage: dto.NewClaudeMessagesBillingUsage(&dto.ClaudeUsage{
			InputTokens:              70,
			CacheReadInputTokens:     30,
			CacheCreationInputTokens: 20,
			OutputTokens:             7,
			CacheCreation: &dto.ClaudeCacheCreationUsage{
				Ephemeral5mInputTokens: 12,
				Ephemeral1hInputTokens: 8,
			},
		}),
	}

	summary := calculateTextQuotaSummary(ctx, relayInfo, effectiveBillingUsage(usage))

	require.True(t, summary.IsClaudeUsageSemantic)
	require.Equal(t, dto.BillingUsageSemanticAnthropic, summary.UsageSemantic)
	require.Equal(t, 70, summary.PromptTokens)
	require.Equal(t, 7, summary.CompletionTokens)
	require.Equal(t, 30, summary.CacheTokens)
	require.Equal(t, 20, summary.CacheCreationTokens)
	require.Equal(t, 12, summary.CacheCreationTokens5m)
	require.Equal(t, 8, summary.CacheCreationTokens1h)
	require.Equal(t, 118, summary.Quota)
}

func TestCalculateTextQuotaSummaryUsesGeminiBillingUsageBeforeTopLevelUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	relayInfo := &relaycommon.RelayInfo{
		RelayFormat:     types.RelayFormatOpenAI,
		OriginModelName: "gemini-2.5-flash",
		PriceData: hosttypes.PriceData{
			ModelRatio:      1,
			CompletionRatio: 2,
			CacheRatio:      0.1,
			GroupRatioInfo:  hosttypes.GroupRatioInfo{GroupRatio: 1},
		},
		StartTime: time.Now(),
	}

	usage := &dto.Usage{
		PromptTokens:     999,
		CompletionTokens: 999,
		TotalTokens:      1998,
		BillingUsage: dto.NewGeminiChatBillingUsage(&dto.GeminiUsageMetadata{
			PromptTokenCount:        100,
			ToolUsePromptTokenCount: 5,
			CandidatesTokenCount:    20,
			ThoughtsTokenCount:      3,
			TotalTokenCount:         128,
			CachedContentTokenCount: 7,
		}),
	}

	summary := calculateTextQuotaSummary(ctx, relayInfo, effectiveBillingUsage(usage))

	require.False(t, summary.IsClaudeUsageSemantic)
	require.Equal(t, dto.BillingUsageSemanticGemini, summary.UsageSemantic)
	require.Equal(t, 105, summary.PromptTokens)
	require.Equal(t, 23, summary.CompletionTokens)
	require.Equal(t, 7, summary.CacheTokens)
	require.Equal(t, 128, summary.TotalTokens)
	require.Equal(t, 145, summary.Quota)
}

func TestCalculateTextQuotaSummaryUsesOpenAIBillingUsageBeforeTopLevelUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	relayInfo := &relaycommon.RelayInfo{
		RelayFormat:     types.RelayFormatClaude,
		OriginModelName: "gpt-4o",
		PriceData: hosttypes.PriceData{
			ModelRatio:      1,
			CompletionRatio: 2,
			GroupRatioInfo:  hosttypes.GroupRatioInfo{GroupRatio: 1},
		},
		StartTime: time.Now(),
	}

	usage := &dto.Usage{
		PromptTokens:     999,
		CompletionTokens: 999,
		TotalTokens:      1998,
		BillingUsage: dto.NewOpenAIChatBillingUsage(&dto.Usage{
			PromptTokens:     80,
			CompletionTokens: 9,
			TotalTokens:      89,
		}),
	}

	summary := calculateTextQuotaSummary(ctx, relayInfo, effectiveBillingUsage(usage))

	require.False(t, summary.IsClaudeUsageSemantic)
	require.Equal(t, dto.BillingUsageSemanticOpenAI, summary.UsageSemantic)
	require.Equal(t, 80, summary.PromptTokens)
	require.Equal(t, 9, summary.CompletionTokens)
	require.Equal(t, 89, summary.TotalTokens)
	require.Equal(t, 98, summary.Quota)
}

func TestCalculateTextQuotaSummaryUsesOpenAIResponsesInputTokenDetails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	relayInfo := &relaycommon.RelayInfo{
		RelayFormat:     types.RelayFormatOpenAI,
		OriginModelName: "gpt-4o",
		PriceData: hosttypes.PriceData{
			ModelRatio:      1,
			CompletionRatio: 2,
			CacheRatio:      0.25,
			GroupRatioInfo:  hosttypes.GroupRatioInfo{GroupRatio: 1},
		},
		StartTime: time.Now(),
	}

	responsesUsage := &dto.Usage{
		InputTokens:  100,
		OutputTokens: 10,
		TotalTokens:  110,
		InputTokensDetails: &dto.InputTokenDetails{
			CachedTokens: 40,
		},
	}
	convertedUsage := &dto.Usage{
		PromptTokens:     100,
		CompletionTokens: 10,
		TotalTokens:      110,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens: 40,
		},
		BillingUsage: dto.NewOpenAIResponsesBillingUsage(responsesUsage),
	}

	effectiveUsage := effectiveBillingUsage(convertedUsage)
	require.Equal(t, 40, effectiveUsage.PromptTokensDetails.CachedTokens)
	require.Zero(t, convertedUsage.BillingUsage.OpenAIUsage.PromptTokensDetails.CachedTokens)

	summary := calculateTextQuotaSummary(ctx, relayInfo, effectiveUsage)
	require.Equal(t, 40, summary.CacheTokens)
	// 60 uncached input + 40*0.25 cached input + 10*2 output = 90.
	require.Equal(t, 90, summary.Quota)
}

func TestUsageFromOpenAIBillingUsageNormalizesCacheDetailsWithoutOverwritingCanonicalValues(t *testing.T) {
	responsesUsage := &dto.Usage{
		InputTokens:          100,
		OutputTokens:         10,
		PromptCacheHitTokens: 55,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens: 8,
			TextTokens:   12,
		},
		InputTokensDetails: &dto.InputTokenDetails{
			CachedTokens:         40,
			CachedCreationTokens: 5,
			CacheWriteTokens:     6,
			TextTokens:           60,
			ImageTokens:          7,
			AudioTokens:          9,
		},
	}

	billingUsage := dto.NewOpenAIResponsesBillingUsage(responsesUsage)
	usage := effectiveBillingUsage(&dto.Usage{BillingUsage: billingUsage})

	require.Equal(t, 8, usage.PromptTokensDetails.CachedTokens)
	require.Equal(t, 5, usage.PromptTokensDetails.CachedCreationTokens)
	require.Equal(t, 6, usage.PromptTokensDetails.CacheWriteTokens)
	require.Equal(t, 12, usage.PromptTokensDetails.TextTokens)
	require.Equal(t, 7, usage.PromptTokensDetails.ImageTokens)
	require.Equal(t, 9, usage.PromptTokensDetails.AudioTokens)
	require.Zero(t, billingUsage.OpenAIUsage.PromptTokensDetails.CachedCreationTokens)
}

func TestUsageFromOpenAIBillingUsageFallsBackToPromptCacheHitTokens(t *testing.T) {
	usage := effectiveBillingUsage(&dto.Usage{
		BillingUsage: dto.NewOpenAIChatBillingUsage(&dto.Usage{
			PromptTokens:         100,
			CompletionTokens:     10,
			PromptCacheHitTokens: 35,
		}),
	})

	require.Equal(t, 35, usage.PromptTokensDetails.CachedTokens)
}

func TestCalculateTextQuotaSummaryNormalizesOpenAIResponsesBillingUsageDetails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	relayInfo := &relaycommon.RelayInfo{
		RelayFormat:     types.RelayFormatClaude,
		OriginModelName: "gpt-5.6-sol",
		PriceData: hosttypes.PriceData{
			ModelRatio:         1,
			CompletionRatio:    2,
			CacheRatio:         0.5,
			CacheCreationRatio: 2,
			GroupRatioInfo:     hosttypes.GroupRatioInfo{GroupRatio: 1},
		},
		StartTime: time.Now(),
	}

	responsesDetails := dto.InputTokenDetails{
		CachedTokens:     80,
		CacheWriteTokens: 10,
		TextTokens:       100,
	}
	usage := &dto.Usage{
		PromptTokens:     999,
		CompletionTokens: 999,
		BillingUsage: dto.NewOpenAIResponsesBillingUsage(&dto.Usage{
			InputTokens:        100,
			OutputTokens:       10,
			TotalTokens:        110,
			InputTokensDetails: &responsesDetails,
		}),
	}

	effectiveUsage := effectiveBillingUsage(usage)
	summary := calculateTextQuotaSummary(ctx, relayInfo, effectiveUsage)

	require.Equal(t, dto.BillingUsageSourceOAIResponses, effectiveUsage.UsageSource)
	require.Equal(t, responsesDetails, effectiveUsage.PromptTokensDetails)
	require.Equal(t, 100, summary.PromptTokens)
	require.Equal(t, 10, summary.CompletionTokens)
	require.Equal(t, 80, summary.CacheTokens)
	require.Equal(t, 10, summary.CacheCreationTokens)
	// (100-80-10) + 80*0.5 + 10*2 + 10*2 = 90
	require.Equal(t, 90, summary.Quota)
}

func TestUsageBillingPathForLog(t *testing.T) {
	require.Equal(t, usageBillingPathAnthropic, usageBillingPathForLog(true, &dto.Usage{
		BillingUsage: dto.NewClaudeMessagesBillingUsage(&dto.ClaudeUsage{InputTokens: 1}),
	}))
	invalidBillingUsage := &dto.Usage{
		PromptTokens: 1,
		BillingUsage: &dto.BillingUsage{
			Source:   dto.BillingUsageSourceClaudeMessages,
			Semantic: dto.BillingUsageSemanticAnthropic,
		},
	}
	require.Equal(t, usageBillingPathLocal, usageBillingPathForLog(true, invalidBillingUsage))
	require.Equal(t, usageBillingPathUpstream, usageBillingPathForLog(false, invalidBillingUsage))
	require.Equal(t, usageBillingPathUpstream, usageBillingPathForLog(false, &dto.Usage{}))
	require.Equal(t, usageBillingPathOpenAI, usageBillingPathForLog(false, &dto.Usage{
		BillingUsage: dto.NewOpenAIChatBillingUsage(&dto.Usage{PromptTokens: 1}),
	}))
	require.Equal(t, usageBillingPathAnthropic, usageBillingPathForLog(false, &dto.Usage{
		BillingUsage: dto.NewClaudeMessagesBillingUsage(&dto.ClaudeUsage{InputTokens: 1}),
	}))
	require.Equal(t, usageBillingPathGemini, usageBillingPathForLog(false, &dto.Usage{
		BillingUsage: dto.NewGeminiChatBillingUsage(&dto.GeminiUsageMetadata{PromptTokenCount: 1}),
	}))
	require.Equal(t, usageBillingPathGeminiEstimated, usageBillingPathForLog(true, &dto.Usage{
		BillingUsage: dto.NewEstimatedGeminiChatBillingUsage(&dto.Usage{PromptTokens: 1}),
	}))
}

func TestAppendUsageBillingPathForLogWritesAdminInfo(t *testing.T) {
	other := model.NewLogOther()
	appendUsageBillingPathForLog(other, true, &dto.Usage{
		BillingUsage: dto.NewClaudeMessagesBillingUsage(&dto.ClaudeUsage{InputTokens: 1}),
	})

	adminInfo, ok := other.Snapshot()["admin_info"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, usageBillingPathAnthropic, adminInfo["usage_billing_path"])

	other = model.NewLogOther()
	appendUsageBillingPathForLog(other, true, nil)
	adminInfo, ok = other.Snapshot()["admin_info"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, usageBillingPathLocal, adminInfo["usage_billing_path"])
}

func TestCacheWriteTokensTotal(t *testing.T) {
	t.Run("split cache creation", func(t *testing.T) {
		summary := textQuotaSummary{
			CacheCreationTokens:   50,
			CacheCreationTokens5m: 10,
			CacheCreationTokens1h: 20,
		}
		require.Equal(t, 50, cacheWriteTokensTotal(summary))
	})

	t.Run("legacy cache creation", func(t *testing.T) {
		summary := textQuotaSummary{CacheCreationTokens: 50}
		require.Equal(t, 50, cacheWriteTokensTotal(summary))
	})

	t.Run("split cache creation without aggregate remainder", func(t *testing.T) {
		summary := textQuotaSummary{
			CacheCreationTokens5m: 10,
			CacheCreationTokens1h: 20,
		}
		require.Equal(t, 30, cacheWriteTokensTotal(summary))
	})
}

func TestCalculateTextQuotaSummaryHandlesLegacyClaudeDerivedOpenAIUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	relayInfo := &relaycommon.RelayInfo{
		RelayFormat:     types.RelayFormatOpenAI,
		OriginModelName: "claude-3-7-sonnet",
		PriceData: hosttypes.PriceData{
			ModelRatio:           1,
			CompletionRatio:      5,
			CacheRatio:           0.1,
			CacheCreationRatio:   1.25,
			CacheCreation5mRatio: 1.25,
			CacheCreation1hRatio: 2,
			GroupRatioInfo:       hosttypes.GroupRatioInfo{GroupRatio: 1},
		},
		StartTime: time.Now(),
	}

	usage := &dto.Usage{
		PromptTokens:     62,
		CompletionTokens: 95,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens: 3544,
		},
		ClaudeCacheCreation5mTokens: 586,
	}

	summary := calculateTextQuotaSummary(ctx, relayInfo, usage)

	// 62 + 3544*0.1 + 586*1.25 + 95*5 = 1624.9 => 1624
	require.Equal(t, 1624, summary.Quota)
}

func TestCalculateTextQuotaSummaryBillsOpenAICacheWriteTokens(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	relayInfo := &relaycommon.RelayInfo{
		RelayFormat:     types.RelayFormatOpenAI,
		OriginModelName: "gpt-5.1",
		PriceData: hosttypes.PriceData{
			ModelRatio:         1,
			CompletionRatio:    2,
			CacheRatio:         0.1,
			CacheCreationRatio: 1.25,
			GroupRatioInfo:     hosttypes.GroupRatioInfo{GroupRatio: 1},
		},
		StartTime: time.Now(),
	}

	t.Run("uncached remainder stays positive", func(t *testing.T) {
		usage := &dto.Usage{
			PromptTokens:     1473,
			CompletionTokens: 19,
			PromptTokensDetails: dto.InputTokenDetails{
				CacheWriteTokens: 1470,
			},
		}

		summary := calculateTextQuotaSummary(ctx, relayInfo, usage)

		require.Equal(t, 1470, summary.CacheCreationTokens)
		// (1473-0-1470) + 1470*1.25 + 19*2 = 3 + 1837.5 + 38 = 1878.5 => 1879
		require.Equal(t, 1879, summary.Quota)
	})

	t.Run("uncached remainder clamps to zero", func(t *testing.T) {
		// Real OpenAI payload shape: cached_tokens + cache_write_tokens exceeds
		// prompt_tokens because both are unadjusted prefix counts. The negative
		// remainder must clamp to zero, never turn into a negative base charge.
		usage := &dto.Usage{
			PromptTokens:     3619,
			CompletionTokens: 36,
			PromptTokensDetails: dto.InputTokenDetails{
				CachedTokens:     2921,
				CacheWriteTokens: 3616,
			},
		}

		summary := calculateTextQuotaSummary(ctx, relayInfo, usage)

		require.Equal(t, 3619, summary.PromptTokens)
		require.Equal(t, 3616, summary.CacheCreationTokens)
		// max(3619-2921-3616, 0) + 2921*0.1 + 3616*1.25 + 36*2 = 4884.1 => 4884
		require.Equal(t, 4884, summary.Quota)
	})
}

func TestCalculateTextQuotaSummaryBillsCacheCreationInputTokens(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	relayInfo := &relaycommon.RelayInfo{
		RelayFormat:     types.RelayFormatOpenAI,
		OriginModelName: "cache-creation-input",
		PriceData: hosttypes.PriceData{
			ModelRatio:         1,
			CompletionRatio:    1,
			CacheRatio:         0.1,
			CacheCreationRatio: 1.25,
			GroupRatioInfo:     hosttypes.GroupRatioInfo{GroupRatio: 1},
		},
		StartTime: time.Now(),
	}

	t.Run("creation tokens billed at creation ratio", func(t *testing.T) {
		var usage dto.Usage
		require.NoError(t, common.Unmarshal([]byte(`{"prompt_tokens":1510,"completion_tokens":20,"total_tokens":1530,"prompt_tokens_details":{"cached_tokens":1200,"cache_creation_input_tokens":300,"cache_creation":{"ephemeral_5m_input_tokens":300}}}`), &usage))
		summary := calculateTextQuotaSummary(ctx, relayInfo, &usage)

		assert.Equal(t, 1510, summary.PromptTokens)
		assert.Equal(t, 1200, summary.CacheTokens)
		assert.Equal(t, 300, summary.CacheCreationTokens)
		assert.Zero(t, summary.CacheCreationTokens5m)
		assert.Zero(t, summary.CacheCreationTokens1h)
		// (1510-1200-300) + 1200*0.1 + 300*1.25 + 20 = 525
		assert.Equal(t, 525, summary.Quota)
	})

	t.Run("missing creation field stays in prompt price", func(t *testing.T) {
		var usage dto.Usage
		require.NoError(t, common.Unmarshal([]byte(`{"prompt_tokens":1510,"completion_tokens":20,"total_tokens":1530,"prompt_tokens_details":{"cached_tokens":1200}}`), &usage))
		summary := calculateTextQuotaSummary(ctx, relayInfo, &usage)

		assert.Zero(t, summary.CacheCreationTokens)
		// (1510-1200) + 1200*0.1 + 20 = 450
		assert.Equal(t, 450, summary.Quota)
	})

	t.Run("cache write and creation scalar take the larger count", func(t *testing.T) {
		var usage dto.Usage
		require.NoError(t, common.Unmarshal([]byte(`{"prompt_tokens":1510,"completion_tokens":20,"total_tokens":1530,"prompt_tokens_details":{"cached_tokens":1200,"cache_write_tokens":100,"cache_creation_input_tokens":300}}`), &usage))
		summary := calculateTextQuotaSummary(ctx, relayInfo, &usage)

		assert.Equal(t, 300, summary.CacheCreationTokens)
		assert.Zero(t, summary.CacheCreationTokens5m)
		assert.Zero(t, summary.CacheCreationTokens1h)
		assert.Equal(t, 525, summary.Quota)
	})
}

// OpenAI 12h cache writes bill at twice the write price and keep their own
// count in the consume log, with ratio and expression pricing alike.
func TestPostTextConsumeQuotaBillsOpenAI12hCacheWrites(t *testing.T) {
	truncate(t)
	const userID, channelID = 63, 63
	seedUser(t, userID, 1_000_000)
	seedChannel(t, channelID)
	gin.SetMode(gin.TestMode)
	// The OpenAI prompt caching guide example at gpt-6-astra prices: $10 input,
	// $1 cached, $12.50 30m write and $25 12h write per 1M tokens.
	usage := &dto.Usage{PromptTokens: 12000, TotalTokens: 12000, PromptTokensDetails: dto.InputTokenDetails{
		CachedTokens: 4000, CacheWriteTokens: 7000,
		CacheWriteTokensDetails: &dto.CacheWriteTokenDetails{TTL30mTokens: 3000, TTL12hTokens: 4000},
	}}
	for _, tc := range []struct {
		name     string
		price    hosttypes.PriceData
		expr     string
		ratio12h float64
	}{
		{"ratio", hosttypes.PriceData{ModelRatio: 5, CompletionRatio: 5, CacheRatio: 0.1, CacheCreationRatio: 1.25, CacheCreation12hRatio: 2.5}, "", 2.5},
		{"expression without cc12h", hosttypes.PriceData{}, `tier("standard", p * 10 + c * 50 + cr * 1 + cc * 12.5)`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest("POST", "/v1/responses", nil)
			tc.price.GroupRatioInfo = hosttypes.GroupRatioInfo{GroupRatio: 1}
			info := &relaycommon.RelayInfo{
				UserId:          userID,
				OriginModelName: "gpt-6-astra",
				UsingGroup:      "default",
				StartTime:       time.Now(),
				RelayFormat:     types.RelayFormatOpenAIResponses,
				ChannelMeta:     &relaycommon.ChannelMeta{ChannelId: channelID},
				PriceData:       tc.price,
			}
			if tc.expr != "" {
				info.TieredBillingSnapshot = makeSnapshot(tc.expr, 1, 0, 0)
			}

			PostTextConsumeQuota(ctx, info, usage, nil)

			log := getLastLog(t)
			require.NotNil(t, log)
			// 1000 input + 4000 cached + 3000 30m + 4000 12h writes = $0.1515.
			assert.Equal(t, 75750, log.Quota)
			var other map[string]any
			require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
			assert.Equal(t, float64(7000), other["cache_creation_tokens"])
			assert.Equal(t, float64(7000), other["cache_write_tokens"])
			assert.Equal(t, float64(4000), other["cache_creation_tokens_12h"])
			assert.Equal(t, tc.ratio12h, other["cache_creation_ratio_12h"])
		})
	}
}

// Rankings and dashboards sum quota_data.token_used. Claude reports
// input_tokens without cache reads and writes, so a cached Claude turn must
// still count its whole prompt, as OpenAI-semantic usage already does.
func TestPostTextConsumeQuotaRankingTokensIncludeClaudeCache(t *testing.T) {
	truncate(t)
	const userID, channelID = 64, 64
	seedUser(t, userID, 1_000_000_000)
	seedChannel(t, channelID)
	require.NoError(t, model.DB.AutoMigrate(&model.QuotaData{}))
	originalDataExport := common.DataExportEnabled
	common.DataExportEnabled = true
	model.SaveQuotaDataCache()
	require.NoError(t, model.DB.Exec("DELETE FROM quota_data").Error)
	t.Cleanup(func() {
		common.DataExportEnabled = originalDataExport
		model.DB.Exec("DELETE FROM quota_data")
	})
	gin.SetMode(gin.TestMode)
	// A Claude Code style turn: 3 new input, 40000 cache reads, 1500 cache
	// writes and 200 output tokens; 41703 tokens in total.
	claudeUsage := func() *dto.Usage {
		return &dto.Usage{
			PromptTokens: 3, CompletionTokens: 200, TotalTokens: 203, UsageSemantic: dto.BillingUsageSemanticAnthropic,
			PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 40000, CachedCreationTokens: 1500},
			BillingUsage: dto.NewClaudeMessagesBillingUsage(&dto.ClaudeUsage{
				InputTokens: 3, CacheReadInputTokens: 40000, CacheCreationInputTokens: 1500, OutputTokens: 200,
			}),
		}
	}
	cases := []struct {
		model  string
		format types.RelayFormat
		usage  *dto.Usage
	}{
		{"ranking-claude-messages", types.RelayFormatClaude, claudeUsage()},
		{"ranking-claude-chat", types.RelayFormatOpenAI, claudeUsage()},
		{"ranking-openai", types.RelayFormatOpenAI, &dto.Usage{
			PromptTokens: 41503, CompletionTokens: 200, TotalTokens: 41703,
			PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 40000},
		}},
	}
	for _, tc := range cases {
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Request = httptest.NewRequest("POST", "/v1/messages", nil)
		PostTextConsumeQuota(ctx, &relaycommon.RelayInfo{
			UserId:          userID,
			OriginModelName: tc.model,
			UsingGroup:      "default",
			StartTime:       time.Now(),
			RelayFormat:     tc.format,
			ChannelMeta:     &relaycommon.ChannelMeta{ChannelId: channelID},
			PriceData: hosttypes.PriceData{ModelRatio: 1.5, CompletionRatio: 5, CacheRatio: 0.1, CacheCreationRatio: 1.25,
				GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
		}, tc.usage, nil)
	}
	model.SaveQuotaDataCache()

	config, err := rankingConfig("today")
	require.NoError(t, err)
	snapshot, err := buildRankingsSnapshot(config, time.Now())
	require.NoError(t, err)
	totals := make(map[string]int64)
	for _, row := range snapshot.Models {
		totals[row.ModelName] = row.TotalTokens
	}
	for _, tc := range cases {
		assert.Equal(t, int64(41703), totals[tc.model], tc.model)
	}
}

func TestCalculateTextQuotaSummarySeparatesOpenRouterCacheReadFromPromptBilling(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: "openai/gpt-4.1",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeOpenRouter,
		},
		PriceData: hosttypes.PriceData{
			ModelRatio:         1,
			CompletionRatio:    1,
			CacheRatio:         0.1,
			CacheCreationRatio: 1.25,
			GroupRatioInfo:     hosttypes.GroupRatioInfo{GroupRatio: 1},
		},
		StartTime: time.Now(),
	}

	usage := &dto.Usage{
		PromptTokens:     2604,
		CompletionTokens: 383,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens: 2432,
		},
	}

	summary := calculateTextQuotaSummary(ctx, relayInfo, usage)

	// OpenRouter OpenAI-format display keeps prompt_tokens as total input,
	// but billing still separates normal input from cache read tokens.
	// quota = (2604 - 2432) + 2432*0.1 + 383 = 798.2 => 798
	require.Equal(t, 2604, summary.PromptTokens)
	require.Equal(t, 798, summary.Quota)
}

func TestCalculateTextQuotaSummarySeparatesOpenRouterCacheCreationFromPromptBilling(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: "openai/gpt-4.1",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeOpenRouter,
		},
		PriceData: hosttypes.PriceData{
			ModelRatio:         1,
			CompletionRatio:    1,
			CacheCreationRatio: 1.25,
			GroupRatioInfo:     hosttypes.GroupRatioInfo{GroupRatio: 1},
		},
		StartTime: time.Now(),
	}

	usage := &dto.Usage{
		PromptTokens:     2604,
		CompletionTokens: 383,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedCreationTokens: 100,
		},
	}

	summary := calculateTextQuotaSummary(ctx, relayInfo, usage)

	// prompt_tokens is still logged as total input, but cache creation is billed separately.
	// quota = (2604 - 100) + 100*1.25 + 383 = 3012
	require.Equal(t, 2604, summary.PromptTokens)
	require.Equal(t, 3012, summary.Quota)
}

func TestCalculateTextQuotaSummaryKeepsPrePRClaudeOpenRouterBilling(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	relayInfo := &relaycommon.RelayInfo{
		FinalRequestRelayFormat: types.RelayFormatClaude,
		OriginModelName:         "anthropic/claude-3.7-sonnet",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeOpenRouter,
		},
		PriceData: hosttypes.PriceData{
			ModelRatio:         1,
			CompletionRatio:    1,
			CacheRatio:         0.1,
			CacheCreationRatio: 1.25,
			GroupRatioInfo:     hosttypes.GroupRatioInfo{GroupRatio: 1},
		},
		StartTime: time.Now(),
	}

	usage := &dto.Usage{
		PromptTokens:     2604,
		CompletionTokens: 383,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens: 2432,
		},
	}

	summary := calculateTextQuotaSummary(ctx, relayInfo, usage)

	// Pre-PR PostClaudeConsumeQuota behavior for OpenRouter:
	// prompt = 2604 - 2432 = 172
	// quota = 172 + 2432*0.1 + 383 = 798.2 => 798
	require.True(t, summary.IsClaudeUsageSemantic)
	require.Equal(t, 172, summary.PromptTokens)
	require.Equal(t, 798, summary.Quota)
}

func TestComposeTieredTextQuotaKeepsToolCallSurcharges(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	// 11 $/1K => 0.011 per completed image output, matching the prior fixed low-tier charge.
	operation_setting.SetToolPriceForTest(dto.BuildInToolImageGeneration, 11.0)
	t.Cleanup(func() {
		operation_setting.DeleteToolPriceForTest(dto.BuildInToolImageGeneration)
	})

	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: "o1",
		PriceData: hosttypes.PriceData{
			ModelRatio:      1,
			CompletionRatio: 1,
			GroupRatioInfo:  hosttypes.GroupRatioInfo{GroupRatio: 1},
		},
		ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{
			BuiltInTools: map[string]*relaycommon.BuildInToolInfo{
				dto.BuildInToolWebSearchPreview: {
					CallCount: 1,
				},
				dto.BuildInToolFileSearch: {
					CallCount: 2,
				},
				dto.BuildInToolImageGeneration: {
					CallCount: 1,
				},
			},
		},
		TieredBillingSnapshot: &billingexpr.BillingSnapshot{
			BillingMode:               "tiered_expr",
			GroupRatio:                1,
			EstimatedQuotaBeforeGroup: 1000,
		},
		StartTime: time.Now(),
	}

	usage := &dto.Usage{
		PromptTokens:     100,
		CompletionTokens: 50,
		TotalTokens:      150,
	}

	summary := calculateTextQuotaSummary(ctx, relayInfo, usage)
	quota := composeTieredTextQuota(relayInfo, summary, 1000, &billingexpr.TieredResult{
		ActualQuotaBeforeGroup: 1000,
		ActualQuotaAfterGroup:  1000,
	})

	require.Equal(t, int64(13000), summary.ToolCallSurchargeQuota.Round(0).IntPart())
	require.Equal(t, 14000, quota)
}

func TestComposeTieredTextQuotaFallbackKeepsToolCallSurcharges(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: "claude-3-7-sonnet",
		PriceData: hosttypes.PriceData{
			ModelRatio:      1,
			CompletionRatio: 1,
			GroupRatioInfo:  hosttypes.GroupRatioInfo{GroupRatio: 1.25},
		},
		ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{
			BuiltInTools: map[string]*relaycommon.BuildInToolInfo{
				dto.BuildInToolWebSearch: {ToolName: dto.BuildInToolWebSearch, CallCount: 2},
			},
		},
		TieredBillingSnapshot: &billingexpr.BillingSnapshot{
			BillingMode:               "tiered_expr",
			GroupRatio:                1.25,
			EstimatedQuotaBeforeGroup: 1000,
		},
		StartTime: time.Now(),
	}

	usage := &dto.Usage{
		PromptTokens:     100,
		CompletionTokens: 50,
		TotalTokens:      150,
	}

	summary := calculateTextQuotaSummary(ctx, relayInfo, usage)
	quota := composeTieredTextQuota(relayInfo, summary, 1250, nil)

	require.Equal(t, int64(12500), summary.ToolCallSurchargeQuota.Round(0).IntPart())
	require.Equal(t, 13750, quota)
}

func TestComposeTieredTextQuotaErrorFallbackUsesPreConsumedQuota(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: "claude-3-7-sonnet",
		PriceData: hosttypes.PriceData{
			ModelRatio:      1,
			CompletionRatio: 1,
			GroupRatioInfo:  hosttypes.GroupRatioInfo{GroupRatio: 1.25},
		},
		ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{
			BuiltInTools: map[string]*relaycommon.BuildInToolInfo{
				dto.BuildInToolWebSearch: {ToolName: dto.BuildInToolWebSearch, CallCount: 2},
			},
		},
		TieredBillingSnapshot: &billingexpr.BillingSnapshot{
			BillingMode:               "tiered_expr",
			GroupRatio:                1.25,
			EstimatedQuotaBeforeGroup: 1000,
		},
		StartTime: time.Now(),
	}

	usage := &dto.Usage{
		PromptTokens:     100,
		CompletionTokens: 50,
		TotalTokens:      150,
	}

	summary := calculateTextQuotaSummary(ctx, relayInfo, usage)

	// tieredResult=nil simulates a settlement error where TryTieredSettle
	// falls back to FinalPreConsumedQuota (2000), which differs from
	// EstimatedQuotaBeforeGroup * GroupRatio (1250).
	preConsumedFallback := 2000
	quota := composeTieredTextQuota(relayInfo, summary, preConsumedFallback, nil)

	require.Equal(t, int64(12500), summary.ToolCallSurchargeQuota.Round(0).IntPart())
	require.Equal(t, 14500, quota)
}

// TestTryTieredSettleRecordsClampOnOverflow guards that an oversized tiered
// settlement both saturates the quota and records the clamp on RelayInfo, so
// every consume path (text, audio, WSS) can surface it under admin_info.
func TestTryTieredSettleRecordsClampOnOverflow(t *testing.T) {
	// exprOutput = p * 1e12; quotaBeforeGroup = p*1e12 / 1e6 * 5e5 far exceeds
	// the supported single-request range and must saturate.
	exprStr := `tier("base", p * 1000000000000)`
	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: "overflow-model",
		TieredBillingSnapshot: &billingexpr.BillingSnapshot{
			BillingMode:  "tiered_expr",
			ExprString:   exprStr,
			ExprHash:     billingexpr.ExprHashString(exprStr),
			GroupRatio:   1,
			QuotaPerUnit: 500_000,
		},
	}

	ok, quota, result := TryTieredSettle(relayInfo, billingexpr.TokenParams{P: 1_000_000_000})

	require.True(t, ok)
	require.NotNil(t, result)
	require.Equal(t, common.MaxQuota, quota, "oversized settlement must clamp, never wrap negative")
	require.NotNil(t, relayInfo.QuotaClamp, "clamp must be recorded on RelayInfo for admin auditing")
	require.Equal(t, common.QuotaClampOverflow, relayInfo.QuotaClamp.Kind)
}

// TestTryTieredSettleNoClampInRange confirms an in-range settlement leaves
// RelayInfo.QuotaClamp nil.
func TestTryTieredSettleNoClampInRange(t *testing.T) {
	exprStr := `tier("base", p * 2 + c * 10)`
	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: "in-range-model",
		TieredBillingSnapshot: &billingexpr.BillingSnapshot{
			BillingMode:  "tiered_expr",
			ExprString:   exprStr,
			ExprHash:     billingexpr.ExprHashString(exprStr),
			GroupRatio:   1,
			QuotaPerUnit: 500_000,
		},
	}

	ok, _, result := TryTieredSettle(relayInfo, billingexpr.TokenParams{P: 1000, C: 500})

	require.True(t, ok)
	require.NotNil(t, result)
	require.Nil(t, relayInfo.QuotaClamp, "in-range settlement must not record a clamp")
}

func TestCalculateTextQuotaSummaryFixedPriceAppliesImageCountOnceAndAllowsOverride(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	priceData := hosttypes.PriceData{
		ModelPrice: 0.12,
		UsePrice:   true,
		GroupRatioInfo: hosttypes.GroupRatioInfo{
			GroupRatio: 1,
		},
	}
	priceData.AddOtherRatio("n", 3)
	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: "dall-e-3",
		PriceData:       priceData,
		StartTime:       time.Now(),
	}
	usage := &dto.Usage{PromptTokens: 1, TotalTokens: 1}

	summary := calculateTextQuotaSummary(ctx, relayInfo, usage)
	require.Equal(t, 180000, summary.Quota)

	// An adaptor-reported actual count replaces the requested count rather
	// than multiplying it a second time.
	relayInfo.PriceData.AddOtherRatio("n", 2)
	summary = calculateTextQuotaSummary(ctx, relayInfo, usage)
	require.Equal(t, 120000, summary.Quota)
}

func TestCalculateTextToolCallSurchargeGeneralizedBuiltInTools(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())

	operation_setting.SetToolPriceForTest("my_fn", 5.0)
	t.Cleanup(func() {
		operation_setting.DeleteToolPriceForTest("my_fn")
	})

	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: "o1",
		ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{
			BuiltInTools: map[string]*relaycommon.BuildInToolInfo{
				dto.BuildInToolWebSearchPreview: {CallCount: 2},
				"my_fn":                         {CallCount: 3},
				"unpriced":                      {CallCount: 5},
			},
		},
	}
	summary := &textQuotaSummary{
		ModelName:  "o1",
		GroupRatio: 1,
	}

	surcharge := calculateTextToolCallSurcharge(ctx, relayInfo, summary)
	expected := decimal.NewFromFloat((10.0*2 + 5.0*3) / 1000).Mul(decimal.NewFromFloat(common.QuotaPerUnit))
	assert.True(t, expected.Equal(surcharge), "got %s want %s", surcharge, expected)
	require.Len(t, summary.ToolSurchargeItems, 2)
	assert.Equal(t, "my_fn", summary.ToolSurchargeItems[0].Name)
	assert.Equal(t, 3, summary.ToolSurchargeItems[0].Count)
	assert.Equal(t, 5.0, summary.ToolSurchargeItems[0].Price)
	assert.Equal(t, dto.BuildInToolWebSearchPreview, summary.ToolSurchargeItems[1].Name)
	assert.Equal(t, 2, summary.ToolSurchargeItems[1].Count)
	assert.Equal(t, 10.0, summary.ToolSurchargeItems[1].Price)
}

func TestCalculateTextToolCallSurchargeKeepsSearchPreviewFallbackWithCustomFunctions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())

	operation_setting.SetToolPriceForTest("my_fn", 5)
	t.Cleanup(func() {
		operation_setting.DeleteToolPriceForTest("my_fn")
	})

	relayInfo := &relaycommon.RelayInfo{
		RelayMode:       relayconstant.RelayModeChatCompletions,
		OriginModelName: "gpt-4o-search-preview",
		ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{
			BuiltInTools: map[string]*relaycommon.BuildInToolInfo{
				"my_fn": {CallCount: 1},
			},
		},
	}
	summary := &textQuotaSummary{
		ModelName:  relayInfo.OriginModelName,
		GroupRatio: 1,
	}

	surcharge := calculateTextToolCallSurcharge(ctx, relayInfo, summary)

	require.Len(t, summary.ToolSurchargeItems, 2)
	assert.Equal(t, "my_fn", summary.ToolSurchargeItems[0].Name)
	assert.Equal(t, dto.BuildInToolWebSearchPreview, summary.ToolSurchargeItems[1].Name)
	expected := decimal.NewFromFloat((5.0 + 25.0) / 1000).
		Mul(decimal.NewFromFloat(common.QuotaPerUnit))
	assert.True(t, expected.Equal(surcharge), "got %s want %s", surcharge, expected)
}

func TestCalculateTextToolCallSurchargeDoesNotInferSearchForResponses(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	relayInfo := &relaycommon.RelayInfo{
		RelayMode:       relayconstant.RelayModeResponses,
		OriginModelName: "gpt-4o-search-preview",
		ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{
			BuiltInTools: map[string]*relaycommon.BuildInToolInfo{},
		},
	}
	summary := &textQuotaSummary{
		ModelName:  relayInfo.OriginModelName,
		GroupRatio: 1,
	}

	surcharge := calculateTextToolCallSurcharge(ctx, relayInfo, summary)

	assert.True(t, surcharge.IsZero())
	assert.Empty(t, summary.ToolSurchargeItems)
}

// Every BuiltInTools count is bounded by MaxBillableToolCallCount at
// settlement, whatever recorded it (upstream-reported counts and per-item
// counts alike).
func TestCalculateTextToolCallSurchargeClampsCallCount(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())

	for recorded, billed := range map[int]int{5: 5, 10_000: 10_000, 10_005: 10_000} {
		relayInfo := &relaycommon.RelayInfo{
			OriginModelName: "claude-3-7-sonnet",
			ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{
				BuiltInTools: map[string]*relaycommon.BuildInToolInfo{
					dto.BuildInToolWebSearch: {CallCount: recorded},
				},
			},
		}
		summary := &textQuotaSummary{ModelName: relayInfo.OriginModelName, GroupRatio: 1}

		surcharge := calculateTextToolCallSurcharge(ctx, relayInfo, summary)

		assert.Equal(t, []ToolSurchargeItem{{Name: dto.BuildInToolWebSearch, Count: billed, Price: 10}}, summary.ToolSurchargeItems, recorded)
		expected := decimal.NewFromFloat(10.0 * float64(billed) / 1000).Mul(decimal.NewFromFloat(common.QuotaPerUnit))
		assert.True(t, expected.Equal(surcharge), "recorded %d: got %s want %s", recorded, surcharge, expected)
	}
}

func TestMergeToolSurchargeItemsSaturatesCountOverflow(t *testing.T) {
	items := []ToolSurchargeItem{
		{Name: "custom_fn", Count: math.MaxInt, Price: 5},
		{Name: "custom_fn", Count: 1, Price: 5},
	}

	merged := mergeToolSurchargeItems(items)

	require.Len(t, merged, 1)
	assert.Equal(t, math.MaxInt, merged[0].Count)
}

// A zero-token request (e.g. /v1/alpha/search returns no usage) must still
// bill a tool-call surcharge. Regression for the TotalTokens==0 gate zeroing
// out the surcharge quota.
func TestCalculateTextQuotaSummaryZeroTokensStillBillsToolSurcharge(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())

	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: "o1",
		ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{
			BuiltInTools: map[string]*relaycommon.BuildInToolInfo{
				dto.BuildInToolWebSearchPreview: {CallCount: 1},
			},
		},
	}
	relayInfo.PriceData.GroupRatioInfo.GroupRatio = 1

	usage := &dto.Usage{} // zero tokens, mirrors alpha search
	summary := calculateTextQuotaSummary(ctx, relayInfo, usage)

	require.Equal(t, 0, summary.TotalTokens)
	assert.False(t, summary.ToolCallSurchargeQuota.IsZero(), "surcharge should be computed")
	assert.Greater(t, summary.Quota, 0, "quota must not be zeroed out for a zero-token web search request")
	expected := common.QuotaFromDecimal(summary.ToolCallSurchargeQuota)
	assert.Equal(t, expected, summary.Quota)
}

func TestClaudeCacheOnlyUsageRemainsBillable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name      string
		usage     dto.ClaudeUsage
		wantQuota int
	}{
		{name: "one-hour cache write", usage: dto.ClaudeUsage{CacheCreationInputTokens: 20000, CacheCreation: &dto.ClaudeCacheCreationUsage{Ephemeral1hInputTokens: 20000}}, wantQuota: 100000},
		{name: "five-minute cache write", usage: dto.ClaudeUsage{CacheCreationInputTokens: 100, CacheCreation: &dto.ClaudeCacheCreationUsage{Ephemeral5mInputTokens: 100}}, wantQuota: 313},
		{name: "cache read", usage: dto.ClaudeUsage{CacheReadInputTokens: 100}, wantQuota: 25},
		{name: "no usage", usage: dto.ClaudeUsage{}, wantQuota: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			info := &relaycommon.RelayInfo{
				RelayFormat:     types.RelayFormatClaude,
				OriginModelName: "claude-opus-4-8",
				PriceData: hosttypes.PriceData{
					ModelRatio: 2.5, CompletionRatio: 5, CacheRatio: 0.1,
					CacheCreationRatio: 1.25, CacheCreation5mRatio: 1.25, CacheCreation1hRatio: 2,
					GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1},
				},
			}
			usage := &dto.Usage{UsageSemantic: dto.BillingUsageSemanticAnthropic, BillingUsage: dto.NewClaudeMessagesBillingUsage(&tc.usage)}
			summary := calculateTextQuotaSummary(ctx, info, effectiveBillingUsage(usage))
			assert.Zero(t, summary.PromptTokens)
			assert.Zero(t, summary.CompletionTokens)
			assert.Equal(t, tc.wantQuota, summary.Quota)
			assert.Equal(t, tc.wantQuota > 0, summary.hasBillableUsage())
			t.Logf("input=%d output=%d quota=%d", summary.PromptTokens, summary.CompletionTokens, summary.Quota)
		})
	}
}

func TestCalculateTextQuotaSummaryDoesNotApplyRequestMultipliersToToolSurcharge(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())

	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: "o1",
		PriceData: hosttypes.PriceData{
			ModelRatio:      1,
			CompletionRatio: 1,
			GroupRatioInfo:  hosttypes.GroupRatioInfo{GroupRatio: 1},
		},
		ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{
			BuiltInTools: map[string]*relaycommon.BuildInToolInfo{
				dto.BuildInToolWebSearchPreview: {CallCount: 1},
			},
		},
	}
	relayInfo.PriceData.AddOtherRatio("n", 3)

	summary := calculateTextQuotaSummary(ctx, relayInfo, &dto.Usage{})

	expected := decimal.NewFromFloat(10.0 / 1000).Mul(decimal.NewFromFloat(common.QuotaPerUnit))
	assert.True(t, expected.Equal(summary.ToolCallSurchargeQuota))
	assert.Equal(t, common.QuotaFromDecimal(expected), summary.Quota)
}

func TestCalculateTextToolCallSurchargeGeminiGoogleSearch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())

	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: "gemini-3.7-flash",
		ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{
			BuiltInTools: map[string]*relaycommon.BuildInToolInfo{
				dto.BuildInToolGoogleSearch: {ToolName: dto.BuildInToolGoogleSearch, CallCount: 1},
			},
		},
	}
	summary := &textQuotaSummary{ModelName: "gemini-3.7-flash", GroupRatio: 1}

	surcharge := calculateTextToolCallSurcharge(ctx, relayInfo, summary)
	expected := decimal.NewFromFloat(14.0 / 1000).Mul(decimal.NewFromFloat(common.QuotaPerUnit))
	assert.True(t, expected.Equal(surcharge), "got %s want %s", surcharge, expected)
	require.Len(t, summary.ToolSurchargeItems, 1)
	assert.Equal(t, dto.BuildInToolGoogleSearch, summary.ToolSurchargeItems[0].Name)
	assert.Equal(t, 1, summary.ToolSurchargeItems[0].Count)
	assert.Equal(t, 14.0, summary.ToolSurchargeItems[0].Price)
}

func TestCalculateTextToolCallSurchargeGeminiFunctionCall(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())

	operation_setting.SetToolPriceForTest("gemini_surcharge_fn", 5.0)
	t.Cleanup(func() {
		operation_setting.DeleteToolPriceForTest("gemini_surcharge_fn")
	})

	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: "gemini-2.5-flash",
		ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{
			BuiltInTools: map[string]*relaycommon.BuildInToolInfo{
				"gemini_surcharge_fn": {CallCount: 2},
			},
		},
	}
	summary := &textQuotaSummary{ModelName: "gemini-2.5-flash", GroupRatio: 1}

	surcharge := calculateTextToolCallSurcharge(ctx, relayInfo, summary)
	expected := decimal.NewFromFloat(5.0 * 2 / 1000).Mul(decimal.NewFromFloat(common.QuotaPerUnit))
	assert.True(t, expected.Equal(surcharge), "got %s want %s", surcharge, expected)
	require.Len(t, summary.ToolSurchargeItems, 1)
	assert.Equal(t, "gemini_surcharge_fn", summary.ToolSurchargeItems[0].Name)
	assert.Equal(t, 2, summary.ToolSurchargeItems[0].Count)
	assert.Equal(t, 5.0, summary.ToolSurchargeItems[0].Price)

	other := model.NewLogOther()
	appendToolSurchargeLogInfo(other, summary.ToolSurchargeItems)
	assert.Equal(t, summary.ToolSurchargeItems, other.Snapshot()["tool_surcharges"])
}

func TestCalculateTextToolCallSurchargeImageGenerationDefaultPrice(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	t.Cleanup(func() {
		operation_setting.DeleteToolPriceForTest(dto.BuildInToolImageGeneration)
	})

	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: "gpt-5.1",
		ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{
			BuiltInTools: map[string]*relaycommon.BuildInToolInfo{
				dto.BuildInToolImageGeneration: {CallCount: 2},
			},
		},
	}
	summary := &textQuotaSummary{ModelName: "gpt-5.1", GroupRatio: 1.5}

	surcharge := calculateTextToolCallSurcharge(ctx, relayInfo, summary)
	expected := decimal.NewFromFloat(150.0).
		Mul(decimal.NewFromInt(2)).
		Div(decimal.NewFromInt(1000)).
		Mul(decimal.NewFromFloat(1.5)).
		Mul(decimal.NewFromFloat(common.QuotaPerUnit))
	assert.True(t, expected.Equal(surcharge), "got %s want %s", surcharge, expected)
	require.Len(t, summary.ToolSurchargeItems, 1)
	assert.Equal(t, dto.BuildInToolImageGeneration, summary.ToolSurchargeItems[0].Name)
	assert.Equal(t, 2, summary.ToolSurchargeItems[0].Count)
	assert.Equal(t, 150.0, summary.ToolSurchargeItems[0].Price)
}

func TestCalculateTextToolCallSurchargeImageGenerationExplicitZeroDisables(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	operation_setting.SetToolPriceForTest(dto.BuildInToolImageGeneration, 0)
	t.Cleanup(func() {
		operation_setting.DeleteToolPriceForTest(dto.BuildInToolImageGeneration)
	})

	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: "gpt-5.1",
		ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{
			BuiltInTools: map[string]*relaycommon.BuildInToolInfo{
				dto.BuildInToolImageGeneration: {CallCount: 3},
			},
		},
	}
	summary := &textQuotaSummary{ModelName: "gpt-5.1", GroupRatio: 1}

	surcharge := calculateTextToolCallSurcharge(ctx, relayInfo, summary)
	assert.True(t, surcharge.IsZero())
	assert.Empty(t, summary.ToolSurchargeItems)
}

func TestCalculateTextQuotaSummaryImageGenerationUsesStructuredSurcharge(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	t.Cleanup(func() {
		operation_setting.DeleteToolPriceForTest(dto.BuildInToolImageGeneration)
	})

	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: "gpt-5.1",
		ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{
			BuiltInTools: map[string]*relaycommon.BuildInToolInfo{
				dto.BuildInToolImageGeneration: {CallCount: 1},
			},
		},
	}
	relayInfo.PriceData.GroupRatioInfo.GroupRatio = 1
	relayInfo.PriceData.ModelRatio = 1
	relayInfo.PriceData.CompletionRatio = 1

	usage := &dto.Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15}
	summary := calculateTextQuotaSummary(ctx, relayInfo, usage)

	require.Len(t, summary.ToolSurchargeItems, 1)
	assert.Equal(t, dto.BuildInToolImageGeneration, summary.ToolSurchargeItems[0].Name)
	assert.Equal(t, 1, summary.ToolSurchargeItems[0].Count)
	assert.Equal(t, 150.0, summary.ToolSurchargeItems[0].Price)

	expectedSurcharge := decimal.NewFromFloat(150.0 / 1000).Mul(decimal.NewFromFloat(common.QuotaPerUnit))
	assert.True(t, expectedSurcharge.Equal(summary.ToolCallSurchargeQuota),
		"got %s want %s", summary.ToolCallSurchargeQuota, expectedSurcharge)
	assert.Greater(t, summary.Quota, 0)
}

func TestAppendToolSurchargeLogInfoWritesOnlyStructuredFields(t *testing.T) {
	items := []ToolSurchargeItem{
		{Name: dto.BuildInToolWebSearch, Count: 2, Price: 10},
		{Name: dto.BuildInToolImageGeneration, Count: 1, Price: 150},
	}
	other := model.NewLogOther()

	appendToolSurchargeLogInfo(other, items)

	fields := other.Snapshot()
	assert.Equal(t, items, fields["tool_surcharges"])
	assert.NotContains(t, fields, "web_search")
	assert.NotContains(t, fields, "web_search_call_count")
	assert.NotContains(t, fields, "web_search_price")
	assert.NotContains(t, fields, "file_search")
	assert.NotContains(t, fields, "image_generation_call")
	assert.NotContains(t, fields, "image_generation_call_price")
}

// A request whose upstream returns no usage is logged without a charge. The
// reason is stored as content_parts, which the web console renders in the
// viewer's language; content keeps the English text.
func TestPostTextConsumeQuotaLogsMissingUsageAsStructuredContent(t *testing.T) {
	truncate(t)
	const userID, channelID = 62, 62
	seedUser(t, userID, 10_000)
	seedChannel(t, channelID)
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	info := &relaycommon.RelayInfo{
		UserId:          userID,
		OriginModelName: "missing-usage-model",
		UsingGroup:      "default",
		StartTime:       time.Now(),
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelId: channelID},
		PriceData:       hosttypes.PriceData{ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
	}

	PostTextConsumeQuota(ctx, info, &dto.Usage{}, nil)

	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Zero(t, log.Quota)
	assert.Equal(t, "Upstream returned no usage, so nothing was charged (possibly an upstream timeout)", log.Content)
	var other map[string]any
	require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
	assert.Equal(t, []any{
		map[string]any{"key": "Upstream returned no usage, so nothing was charged (possibly an upstream timeout)"},
	}, other["content_parts"])
}

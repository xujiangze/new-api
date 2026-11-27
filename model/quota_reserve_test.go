package model

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func createReserveTestUser(t *testing.T, quota int) User {
	t.Helper()
	user := User{
		Username:    "reserve-user-" + common.GetRandomString(6),
		Password:    "unused-password-hash",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AuthVersion: 1,
		Quota:       quota,
		AffCode:     "reserve-aff-" + common.GetRandomString(8),
	}
	require.NoError(t, DB.Create(&user).Error)
	return user
}

func createReserveTestToken(t *testing.T, remainQuota int) Token {
	t.Helper()
	token := Token{
		UserId:      1,
		Key:         "reserve-token-" + common.GetRandomString(8),
		Name:        "reserve-test",
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
		RemainQuota: remainQuota,
	}
	require.NoError(t, token.Insert())
	return token
}

func getUserQuotaFromDB(t *testing.T, id int) int {
	t.Helper()
	var user User
	require.NoError(t, DB.Select("quota").First(&user, id).Error)
	return user.Quota
}

func getTokenFromDB(t *testing.T, id int) Token {
	t.Helper()
	var token Token
	require.NoError(t, DB.First(&token, id).Error)
	return token
}

func resetBatchUpdateTestState(t *testing.T) {
	t.Helper()
	oldBatchEnabled := common.BatchUpdateEnabled
	common.BatchUpdateEnabled = false
	for i := range BatchUpdateTypeCount {
		batchUpdateLocks[i].Lock()
		batchUpdateStores[i] = make(map[int]int)
		if i == BatchUpdateTypeUserQuota {
			batchUserQuotaOperations = make(map[int][]*promotionStarWalletOperation)
			batchUserQuotaOverflow = make(map[int]bool)
		}
		batchUpdateLocks[i].Unlock()
	}
	t.Cleanup(func() {
		common.BatchUpdateEnabled = oldBatchEnabled
		for i := range BatchUpdateTypeCount {
			batchUpdateLocks[i].Lock()
			batchUpdateStores[i] = make(map[int]int)
			if i == BatchUpdateTypeUserQuota {
				batchUserQuotaOperations = make(map[int][]*promotionStarWalletOperation)
				batchUserQuotaOverflow = make(map[int]bool)
			}
			batchUpdateLocks[i].Unlock()
		}
	})
}

func TestTryReserveQuotaWithoutRedis(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)

	user := createReserveTestUser(t, 100)
	reserved, err := TryReserveUserQuota(user.Id, 60)
	require.NoError(t, err)
	assert.True(t, reserved)
	assert.Equal(t, 40, getUserQuotaFromDB(t, user.Id))

	reserved, err = TryReserveUserQuota(user.Id, 41)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.Equal(t, 40, getUserQuotaFromDB(t, user.Id))

	token := createReserveTestToken(t, 80)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 25, false)
	require.NoError(t, err)
	assert.True(t, reserved)
	reloaded := getTokenFromDB(t, token.Id)
	assert.Equal(t, 55, reloaded.RemainQuota)
	assert.Equal(t, 25, reloaded.UsedQuota)

	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 56, false)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.Equal(t, 55, getTokenFromDB(t, token.Id).RemainQuota)
	// Legacy callers require no promotion schema or trace. Zero reservations
	// are no-ops, and decreasing a missing user retains its historical nil error.
	reserved, err = TryReserveUserQuota(user.Id, 0)
	require.NoError(t, err)
	assert.True(t, reserved)
	require.NoError(t, IncreaseUserQuota(user.Id, 0, true), "SQLite reports its matched zero-delta row")
	require.NoError(t, DecreaseUserQuota(user.Id, 0, true))
	require.NoError(t, DecreaseUserQuota(user.Id+1000000, 1, true))
	assert.Equal(t, 40, getUserQuotaFromDB(t, user.Id))
}

func TestRedisBatchReserveNeverFallsBackToStaleDatabaseBalance(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	useUserCacheMiniRedis(t)
	common.BatchUpdateEnabled = true

	user := createReserveTestUser(t, 10)
	reserved, err := TryReserveUserQuota(user.Id, 8)
	require.NoError(t, err)
	assert.True(t, reserved)
	assert.Equal(t, 10, getUserQuotaFromDB(t, user.Id), "batch delta is not flushed yet")

	reserved, err = TryReserveUserQuota(user.Id, 3)
	require.NoError(t, err)
	assert.False(t, reserved, "stale DB balance must not authorize a second spend")
	cachedUser, err := GetUserCache(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 2, cachedUser.Quota)

	token := createReserveTestToken(t, 9)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 7, false)
	require.NoError(t, err)
	assert.True(t, reserved)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 3, false)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.Equal(t, 9, getTokenFromDB(t, token.Id).RemainQuota)

	batchUpdate()
	assert.Equal(t, 2, getUserQuotaFromDB(t, user.Id))
	reloadedToken := getTokenFromDB(t, token.Id)
	assert.Equal(t, 2, reloadedToken.RemainQuota)
	assert.Equal(t, 7, reloadedToken.UsedQuota)
}

func TestBatchUpdateAccumulatesTwoMaximumRequestCharges(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	common.BatchUpdateEnabled = true

	user := createReserveTestUser(t, common.MaxQuota*2+100)
	require.NoError(t, DecreaseUserQuota(user.Id, common.MaxQuota, false))
	require.NoError(t, DecreaseUserQuota(user.Id, common.MaxQuota, false))

	batchUpdate()
	assert.Equal(t, 100, getUserQuotaFromDB(t, user.Id))
}

func TestBatchUpdateAccumulatorSaturatesOverflow(t *testing.T) {
	resetBatchUpdateTestState(t)

	addNewRecord(BatchUpdateTypeUserQuota, 1, math.MaxInt)
	addNewRecord(BatchUpdateTypeUserQuota, 1, 1)
	batchUpdateLocks[BatchUpdateTypeUserQuota].Lock()
	assert.Equal(t, math.MaxInt, batchUpdateStores[BatchUpdateTypeUserQuota][1])
	batchUpdateLocks[BatchUpdateTypeUserQuota].Unlock()

	batchUpdateLocks[BatchUpdateTypeUserQuota].Lock()
	batchUpdateStores[BatchUpdateTypeUserQuota] = make(map[int]int)
	batchUpdateLocks[BatchUpdateTypeUserQuota].Unlock()
	addNewRecord(BatchUpdateTypeUserQuota, 1, math.MinInt)
	addNewRecord(BatchUpdateTypeUserQuota, 1, -1)
	batchUpdateLocks[BatchUpdateTypeUserQuota].Lock()
	assert.Equal(t, math.MinInt, batchUpdateStores[BatchUpdateTypeUserQuota][1])
	batchUpdateLocks[BatchUpdateTypeUserQuota].Unlock()
}

func TestReserveFallsBackToDatabaseWhenRedisIsUnavailable(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	server := useUserCacheMiniRedis(t)

	user := createReserveTestUser(t, 20)
	require.NoError(t, populateUserCache(user))
	server.Close()

	// Redis 故障时降级为数据库条件更新：服务保持可用且不会超扣。
	reserved, err := TryReserveUserQuota(user.Id, 5)
	require.NoError(t, err)
	assert.True(t, reserved)
	assert.Equal(t, 15, getUserQuotaFromDB(t, user.Id))

	reserved, err = TryReserveUserQuota(user.Id, 16)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.Equal(t, 15, getUserQuotaFromDB(t, user.Id))
}

func TestSynchronousReserveCompensatesCacheWhenPersistenceFails(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	useUserCacheMiniRedis(t)

	user := createReserveTestUser(t, 10)
	require.NoError(t, populateUserCache(user))
	require.NoError(t, DB.Delete(&user).Error)

	reserved, err := TryReserveUserQuota(user.Id, 6)
	assert.False(t, reserved)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	cached, cacheErr := cacheGetUserBase(user.Id)
	require.NoError(t, cacheErr)
	assert.Equal(t, 10, cached.Quota)

	token := createReserveTestToken(t, 12)
	_, err = GetTokenByKey(token.Key, true)
	require.NoError(t, err)
	require.NoError(t, DB.Delete(&token).Error)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 7, false)
	assert.False(t, reserved)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	cachedToken, cacheErr := cacheGetTokenByKey(token.Key)
	require.NoError(t, cacheErr)
	assert.Equal(t, 12, cachedToken.RemainQuota)
	assert.Zero(t, cachedToken.UsedQuota)
}

type promotionStarWalletFaultPool struct {
	gorm.ConnPool
	fault      func(string) error
	failCommit bool
}

func (pool promotionStarWalletFaultPool) BeginTx(ctx context.Context, options *sql.TxOptions) (gorm.ConnPool, error) {
	if beginner, ok := pool.ConnPool.(gorm.ConnPoolBeginner); ok {
		tx, err := beginner.BeginTx(ctx, options)
		if err != nil {
			return nil, err
		}
		return &promotionStarWalletFaultTx{Tx: tx.(gorm.Tx), fault: pool.fault, failCommit: pool.failCommit}, nil
	}
	beginner, ok := pool.ConnPool.(gorm.TxBeginner)
	if !ok {
		return nil, gorm.ErrInvalidTransaction
	}
	tx, err := beginner.BeginTx(ctx, options)
	if err != nil {
		return nil, err
	}
	return &promotionStarWalletFaultTx{Tx: tx, fault: pool.fault, failCommit: pool.failCommit}, nil
}

type promotionStarWalletFaultTx struct {
	gorm.Tx
	fault          func(string) error
	failCommit     bool
	walletMutation bool
}

func (tx *promotionStarWalletFaultTx) Commit() error {
	if tx.failCommit && tx.walletMutation {
		_ = tx.Tx.Rollback()
		return errors.New("injected wallet commit failure")
	}
	return tx.Tx.Commit()
}

func (tx *promotionStarWalletFaultTx) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if err := tx.fault(query); err != nil {
		return nil, err
	}
	if strings.HasPrefix(strings.ToUpper(query), "UPDATE") && strings.Contains(query, "promotion_test_users") {
		tx.walletMutation = true
	}
	return tx.Tx.ExecContext(ctx, query, args...)
}

func promotionStarWalletTestTrace(t *testing.T, key string, phase string, quota int) (User, *PromotionStarFundingTrace, int64) {
	t.Helper()
	promoter, invitee := promotionStarTestUsers(t)
	at := time.Now().Add(-time.Hour).UnixMilli()
	_, err := SetPromotionStarProfile(PromotionStarProfileInput{UserID: promoter.Id, Status: PromotionStarStatusActive,
		RateBPS: 1250, EffectiveAtMS: at, OperatorID: 99, Reason: "Approved"})
	require.NoError(t, err)
	promotionStarTestAutoPolicy(t, promoter, true, 0)
	require.NoError(t, DB.Model(&User{}).Where("id = ?", invitee.Id).Update("quota", quota).Error)
	invitee.Quota = quota
	_, err = RecordPromotionStarEvent(nil, PromotionStarEventInput{EventKey: key, UserID: invitee.Id, Kind: PromotionStarKindConsumption,
		Source: PromotionStarSourceWalletUsage, Quota: "0", State: PromotionStarEventProvisional})
	require.NoError(t, err)
	trace := NewPromotionStarFundingTrace(key, invitee.Id, phase)
	require.NotNil(t, trace)
	return invitee, trace, at + 1000
}

func TestPromotionStarWalletEvidenceFailuresPreserveAcceptedReserve(t *testing.T) {
	for _, failure := range []string{"savepoint", "receipt", "intent", "wallet", "commit"} {
		t.Run(failure, func(t *testing.T) {
			promotionStarTestDB(t, "sqlite")
			resetBatchUpdateTestState(t)
			useUserCacheMiniRedis(t)
			key := "request:fault-" + failure
			invitee, trace, at := promotionStarWalletTestTrace(t, key, PromotionStarFundingCharge, 100)
			require.NoError(t, populateUserCache(invitee))
			originalPool := DB.Statement.ConnPool
			fault := func(query string) error {
				upper := strings.ToUpper(query)
				switch {
				case failure == "savepoint" && strings.HasPrefix(upper, "SAVEPOINT"):
					return errors.New("injected evidence savepoint failure")
				case failure == "receipt" && strings.HasPrefix(upper, "INSERT") && strings.Contains(query, "promotion_star_wallet_receipts"):
					return errors.New("injected receipt failure")
				case failure == "intent" && strings.HasPrefix(upper, "INSERT") && strings.Contains(query, "promotion_star_wallet_intents"):
					return errors.New("injected intent registration failure")
				case failure == "wallet" && strings.HasPrefix(upper, "UPDATE") && strings.Contains(query, "promotion_test_users") && strings.Contains(query, "quota"):
					return errors.New("injected wallet statement failure")
				}
				return nil
			}
			DB.Statement.ConnPool = promotionStarWalletFaultPool{ConnPool: originalPool, fault: fault, failCommit: failure == "commit"}
			reserved, reserveErr := TryReserveUserQuota(invitee.Id, 30, trace)
			DB.Statement.ConnPool = originalPool
			if failure == "wallet" || failure == "commit" {
				assert.False(t, reserved)
				require.Error(t, reserveErr)
				assert.Equal(t, 100, getUserQuotaFromDB(t, invitee.Id))
			} else {
				assert.True(t, reserved, "secondary evidence failure must not report accepted debit as failed")
				require.NoError(t, reserveErr)
				assert.Equal(t, 70, getUserQuotaFromDB(t, invitee.Id))
			}
			cached, err := cacheGetUserBase(invitee.Id)
			require.NoError(t, err)
			assert.Equal(t, getUserQuotaFromDB(t, invitee.Id), cached.Quota, "Redis compensation matches actual host outcome")
			assert.Error(t, trace.Seal(30, true), "any evidence failure stays sticky in the live collector")
			_, err = FinalizePromotionStarEvent(nil, key, PromotionStarFinalizeInput{Quota: "30", SettledAtMS: at, State: PromotionStarEventReview})
			require.NoError(t, err)
			require.NoError(t, ProcessPromotionStarAutoReviews(10))
			event, err := GetPromotionStarEvent(key)
			require.NoError(t, err)
			assert.Equal(t, PromotionStarEventReview, event.State)
			var receipts int64
			require.NoError(t, DB.Model(&PromotionStarWalletReceipt{}).Count(&receipts).Error)
			assert.Zero(t, receipts)
		})
	}
}

func TestPromotionStarWalletReceiptsAtomicBatchAndZeroNet(t *testing.T) {
	for _, mode := range []string{"zero", "duplicate-marker-failure", "overflow", "deleted"} {
		t.Run(mode, func(t *testing.T) {
			promotionStarTestDB(t, "sqlite")
			resetBatchUpdateTestState(t)
			key := "request:batch-" + mode
			invitee, trace, at := promotionStarWalletTestTrace(t, key, PromotionStarFundingCharge, 100)
			common.BatchUpdateEnabled = true
			require.NoError(t, DecreaseUserQuota(invitee.Id, 30, false, trace))
			expectedQuota := "30"
			if mode == "zero" || mode == "deleted" {
				require.NoError(t, IncreaseUserQuota(invitee.Id, 30, false, trace))
				expectedQuota = "0"
			}
			if mode == "duplicate-marker-failure" {
				batchUpdateLocks[BatchUpdateTypeUserQuota].Lock()
				operation := batchUserQuotaOperations[invitee.Id][0]
				batchUpdateLocks[BatchUpdateTypeUserQuota].Unlock()
				addNewRecord(BatchUpdateTypeUserQuota, invitee.Id, -30, operation)
			}
			if mode == "overflow" {
				addNewRecord(BatchUpdateTypeUserQuota, invitee.Id, math.MaxInt)
				addNewRecord(BatchUpdateTypeUserQuota, invitee.Id, math.MaxInt)
				// Preserve the existing saturating host aggregation semantics, but
				// make its SQL mutation a safe value for checking proof rejection.
				addNewRecord(BatchUpdateTypeUserQuota, invitee.Id, -math.MaxInt)
			}
			finalQuota := 30
			if expectedQuota == "0" {
				finalQuota = 0
			}
			require.NoError(t, trace.Seal(finalQuota, true))
			_, err := FinalizePromotionStarEvent(nil, key, PromotionStarFinalizeInput{Quota: expectedQuota, SettledAtMS: at, State: PromotionStarEventReview})
			require.NoError(t, err)
			originalPool := DB.Statement.ConnPool
			if mode == "duplicate-marker-failure" {
				DB.Statement.ConnPool = promotionStarWalletFaultPool{ConnPool: originalPool, fault: func(query string) error {
					if strings.HasPrefix(strings.ToUpper(query), "UPDATE") && (strings.Contains(query, "funding_invalid_at_ms") || strings.Contains(query, "invalid_reason")) {
						return errors.New("injected invalid-marker failure")
					}
					return nil
				}}
			}
			if mode == "deleted" {
				require.NoError(t, DB.Delete(&invitee).Error)
			}
			batchUpdate()
			DB.Statement.ConnPool = originalPool
			var receipts int64
			require.NoError(t, DB.Model(&PromotionStarWalletReceipt{}).Count(&receipts).Error)
			if mode == "zero" {
				assert.EqualValues(t, 2, receipts, "zero aggregate retains each committed delta receipt")
				assert.Equal(t, 100, getUserQuotaFromDB(t, invitee.Id))
			} else {
				assert.Zero(t, receipts, "inexact or duplicate batch cannot leave even its first receipt")
			}
			require.NoError(t, ProcessPromotionStarAutoReviews(10))
			event, err := GetPromotionStarEvent(key)
			require.NoError(t, err)
			assert.Equal(t, PromotionStarEventReview, event.State)
			if mode == "duplicate-marker-failure" {
				assert.Equal(t, 40, getUserQuotaFromDB(t, invitee.Id), "do not deduplicate the host mutation to match one receipt")
				assert.Zero(t, event.FundingInvalidAtMS, "missing proof alone is fail-closed even when invalidation write failed")
			}
		})
	}
}

func TestTokenCacheInitPreservesLiveQuotaAndFenceBlocksStaleSnapshot(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	server := useUserCacheMiniRedis(t)

	token := createReserveTestToken(t, 100)
	loaded, err := GetTokenByKey(token.Key, true)
	require.NoError(t, err)
	stale := *loaded

	result, err := cacheApplyTokenQuotaDelta(token.Id, token.Key, -70)
	require.NoError(t, err)
	require.Equal(t, cacheQuotaOK, result)

	// 已存在的哈希只刷新 TTL：数据库快照不得覆盖已被原子预扣的余额。
	code, err := cacheInitToken(stale)
	require.NoError(t, err)
	assert.Equal(t, 2, code)
	cached, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assert.Equal(t, 30, cached.RemainQuota)

	// 变更期间：fence 删除缓存并拦截并发读者手中的过期快照。
	require.NoError(t, invalidateTokenCacheForMutation(token.Key))
	code, err = cacheInitToken(stale)
	require.NoError(t, err)
	assert.Zero(t, code, "the pre-mutation snapshot must not be published while fenced")
	_, err = cacheGetTokenByKey(token.Key)
	assert.Error(t, err)

	// fence 过期后可重新从数据库水合。
	server.FastForward(time.Duration(tokenCacheFenceSeconds+1) * time.Second)
	fresh, err := GetTokenByKey(token.Key, false)
	require.NoError(t, err)
	assert.Equal(t, 100, fresh.RemainQuota)
	cached, err = cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assert.Equal(t, 100, cached.RemainQuota)
}

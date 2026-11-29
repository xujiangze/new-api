package controller

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	sqlmysql "github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// The optional database matrix connects only to the explicitly supplied test
// database. It never creates or drops databases, nor drops existing tables.
func setupPromotionStarAPI(t *testing.T) *gin.Engine {
	t.Helper()
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
	previousRedis, previousSecret := common.RedisEnabled, common.SessionSecret
	previousPassword, previousEncryption := common.PasswordLoginEnabled, common.PasswordLoginEncryptionEnabled
	kind := os.Getenv("TEST_SECURITY_DIALECT")
	if kind == "" {
		kind = "sqlite"
	}
	var dialector gorm.Dialector
	databaseType := common.DatabaseTypeSQLite
	switch kind {
	case "sqlite":
		dialector = sqlite.Open(t.TempDir() + "/promotion-api.db?_pragma=busy_timeout(30000)&_pragma=journal_mode(WAL)&_txlock=immediate")
	case "mysql":
		dsn := os.Getenv("TEST_MYSQL_DSN")
		require.NotEmpty(t, dsn)
		config, err := sqlmysql.ParseDSN(dsn)
		require.NoError(t, err)
		host, _, err := net.SplitHostPort(config.Addr)
		require.NoError(t, err)
		require.True(t, net.ParseIP(host).IsLoopback())
		require.Equal(t, "pstar_api", config.DBName, "use the isolated API test database")
		dialector, databaseType = mysql.Open(dsn), common.DatabaseTypeMySQL
	case "postgres":
		dsn := os.Getenv("TEST_POSTGRES_DSN")
		require.NotEmpty(t, dsn)
		parsed, err := url.Parse(dsn)
		require.NoError(t, err)
		require.True(t, net.ParseIP(parsed.Hostname()).IsLoopback())
		require.Equal(t, "/pstar_api", parsed.Path, "use the isolated API test database")
		dialector, databaseType = postgres.Open(dsn), common.DatabaseTypePostgreSQL
	default:
		t.Fatalf("unsupported test database %q", kind)
	}
	db, err := gorm.Open(dialector, &gorm.Config{PrepareStmt: true, Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(databaseType, databaseType)
	common.RedisEnabled, common.SessionSecret = false, "promotion-star-api-test-secret"
	common.PasswordLoginEnabled, common.PasswordLoginEncryptionEnabled = true, false
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMain, previousLog)
		common.RedisEnabled, common.SessionSecret = previousRedis, previousSecret
		common.PasswordLoginEnabled, common.PasswordLoginEncryptionEnabled = previousPassword, previousEncryption
		connection, err := db.DB()
		if err == nil {
			_ = connection.Close()
		}
	})
	var version string
	versionSQL := "SELECT VERSION()"
	if kind == "sqlite" {
		versionSQL = "SELECT sqlite_version()"
	}
	require.NoError(t, db.Raw(versionSQL).Scan(&version).Error)
	t.Logf("database: %s %s", kind, version)
	for range 2 {
		require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSession{}, &model.AuthFlow{}, &model.TwoFA{},
			&model.PasskeyCredential{}, &model.UserAccessToken{}, &model.Option{}, &model.AuditLog{}, &model.Midjourney{},
			&model.PromotionStarProfile{}, &model.PromotionStarRule{}, &model.PromotionStarEvent{}, &model.PromotionStarDaily{}, &model.PromotionStarLedgerEntry{},
			&model.PromotionStarAutoPolicy{}, &model.PromotionStarAutoPolicyChange{}, &model.PromotionStarFundingCapture{}, &model.PromotionStarWalletIntent{}, &model.PromotionStarWalletReceipt{},
			&model.PromotionStarReviewBatch{}, &model.PromotionStarReviewBatchItem{}))
		require.NoError(t, model.InitializePromotionStar(db))
	}
	require.NoError(t, model.EnsureLegacyAccessTokenRetireAt(time.Now().Unix()))
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	self := engine.Group("/api/promotion-star", middleware.DisableCache(), middleware.UserAuth())
	self.GET("/overview", GetPromotionStarOverview)
	self.GET("/invitees", ListPromotionStarInvitees)
	self.GET("/ledger", ListPromotionStarLedger)
	admin := engine.Group("/api/promotion-star/admin", middleware.DisableCache(), middleware.AdminAuth())
	admin.GET("/profiles", ListPromotionStarProfiles)
	admin.GET("/profiles/:user_id", GetPromotionStarProfile)
	admin.GET("/profiles/:user_id/overview", GetPromotionStarOverview)
	admin.GET("/profiles/:user_id/invitees", ListPromotionStarInvitees)
	admin.GET("/profiles/:user_id/ledger", ListPromotionStarLedger)
	admin.GET("/profiles/:user_id/rules", ListPromotionStarRules)
	admin.GET("/profiles/:user_id/events", ListPromotionStarReconciliationEvents)
	admin.GET("/profiles/:user_id/adjustments", ListPromotionStarAdjustments)
	admin.GET("/profiles/:user_id/reconciliation", GetPromotionStarReconciliation)
	admin.GET("/records", LookupPromotionStarRecord)
	admin.GET("/review-events", ListPromotionStarReviewEvents)
	admin.POST("/profiles/:user_id/grant", GrantPromotionStar)
	admin.PATCH("/profiles/:user_id/rate", ChangePromotionStarRate)
	admin.POST("/profiles/:user_id/suspend", SuspendPromotionStar)
	admin.POST("/profiles/:user_id/adjustments", AdjustPromotionStarCommission)
	admin.POST("/review-events/:id/resolve", ResolvePromotionStarReviewEvent)
	admin.POST("/review-batches/preview", PreviewPromotionStarReviewBatch)
	admin.GET("/review-batches/:id", GetPromotionStarReviewBatch)
	admin.POST("/review-batches/:id/execute", ExecutePromotionStarReviewBatch)
	admin.GET("/profiles/:user_id/auto-review", GetPromotionStarAutoReviewPolicy)
	admin.PATCH("/profiles/:user_id/auto-review", SetPromotionStarAutoReviewPolicy)
	engine.GET("/api/user/self", middleware.UserAuth(), GetSelf)
	engine.POST("/api/verify", middleware.UserAuth(), UniversalVerify)
	return engine
}

func promotionStarAPIUser(t *testing.T, role, inviterID int) (*model.User, service.AuthIdentity, string) {
	t.Helper()
	name := fmt.Sprintf("ps-%x", time.Now().UnixNano())
	password, err := common.Password2Hash("promotion-star-test-password")
	require.NoError(t, err)
	user := &model.User{Username: name, DisplayName: name, AffCode: name, Password: password, Role: role,
		Status: common.UserStatusEnabled, AuthVersion: 1, Group: "default", InviterId: inviterID}
	require.NoError(t, model.DB.Create(user).Error)
	identity, token := promotionStarAPISession(t, user.Id)
	return user, identity, token
}

func promotionStarAPISession(t *testing.T, userID int) (service.AuthIdentity, string) {
	t.Helper()
	user, err := model.GetUserById(userID, false)
	require.NoError(t, err)
	sid := fmt.Sprintf("ps-%d-%d", userID, time.Now().UnixNano())
	identity := service.AuthIdentity{UserID: userID, SessionID: sid, UserAuthVersion: user.AuthVersion, SessionVersion: 1}
	require.NoError(t, model.DB.Create(&model.UserSession{SID: sid, UserID: userID, UserAuthVersion: user.AuthVersion,
		Version: 1, Status: model.UserSessionStatusActive, RefreshHash: strings.Repeat("a", 64), LoginMethod: "password",
		CreatedAt: time.Now().Unix(), LastActiveAt: time.Now().Unix(), ExpiresAt: time.Now().Add(time.Hour).Unix()}).Error)
	token, _, err := service.IssueAccessToken(identity)
	require.NoError(t, err)
	return identity, token
}

func promotionStarAPIRequest(engine *gin.Engine, method, path, token, proof, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	if proof != "" {
		request.Header.Set("X-Security-Proof", proof)
	}
	response := httptest.NewRecorder()
	engine.ServeHTTP(response, request)
	return response
}

func promotionStarAPIProof(t *testing.T, identity service.AuthIdentity, scope string, context any) string {
	t.Helper()
	payload, err := common.Marshal(context)
	require.NoError(t, err)
	proof, err := service.VerifySecurityInput(identity, service.VerificationInput{
		Method: service.VerificationMethodPassword, Scope: scope, Context: payload, Password: "promotion-star-test-password",
	})
	require.NoError(t, err)
	return proof.ProofToken
}

func TestPromotionStarAPIAuthorizationAndPrivacy(t *testing.T) {
	engine := setupPromotionStarAPI(t)
	promoter, _, token := promotionStarAPIUser(t, common.RoleCommonUser, 0)
	direct, _, _ := promotionStarAPIUser(t, common.RoleCommonUser, promoter.Id)
	indirect, _, _ := promotionStarAPIUser(t, common.RoleCommonUser, direct.Id)
	other, _, _ := promotionStarAPIUser(t, common.RoleCommonUser, 0)
	unrelated, _, _ := promotionStarAPIUser(t, common.RoleCommonUser, other.Id)
	admin, _, adminToken := promotionStarAPIUser(t, common.RoleAdminUser, 0)
	at := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC).UnixMilli()
	for _, user := range []*model.User{promoter, direct, other} {
		_, err := model.SetPromotionStarProfile(model.PromotionStarProfileInput{UserID: user.Id, Status: model.PromotionStarStatusActive,
			RateBPS: 1250, EffectiveAtMS: at - 1000, OperatorID: admin.Id, Reason: "Manual grant"})
		require.NoError(t, err)
	}
	for i, input := range []struct {
		userID int
		quota  string
	}{{direct.Id, "100"}, {direct.Id, "25"}, {indirect.Id, "900"}, {unrelated.Id, "700"}} {
		_, err := model.RecordPromotionStarEvent(nil, model.PromotionStarEventInput{EventKey: fmt.Sprintf("api-%d-%d", promoter.Id, i),
			Kind: model.PromotionStarKindConsumption, Source: model.PromotionStarSourceWalletUsage, UserID: input.userID,
			Quota: input.quota, SettledAtMS: at + int64(i), State: model.PromotionStarEventPending, InternalEvidence: "PRIVATE request_id token model_name raw_log"})
		require.NoError(t, err)
	}
	require.NoError(t, model.ProcessPromotionStarEvents(100))
	dateRange := "?start_date=2026-11-20&end_date=2026-11-20"
	response := promotionStarAPIRequest(engine, http.MethodGet, "/api/promotion-star/invitees"+dateRange, token, "", "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var invitees struct {
		Data struct {
			Items []map[string]any `json:"items"`
			Total int64            `json:"total"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &invitees))
	require.Len(t, invitees.Data.Items, 1)
	assert.EqualValues(t, 1, invitees.Data.Total)
	assert.EqualValues(t, direct.Id, invitees.Data.Items[0]["user_id"])
	assert.Equal(t, "125", invitees.Data.Items[0]["wallet_consumption"])
	assert.Equal(t, "15.625", invitees.Data.Items[0]["commission_net"])
	assert.NotContains(t, invitees.Data.Items[0], "username")
	assert.NotContains(t, invitees.Data.Items[0], "email")

	response = promotionStarAPIRequest(engine, http.MethodGet, "/api/promotion-star/ledger"+dateRange, token, "", "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var ledger struct {
		Data struct {
			Items []map[string]any `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &ledger))
	require.Len(t, ledger.Data.Items, 1, "same-day usage is summarized, never one row per request")
	assert.Equal(t, "125", ledger.Data.Items[0]["basis_quota"])
	allowed := map[string]bool{"id": true, "day": true, "user_id": true, "invitee_user_id": true, "source": true, "kind": true, "rule_id": true, "rate_bps": true, "basis_quota": true, "commission_quota": true, "public_reason": true}
	for key := range ledger.Data.Items[0] {
		assert.True(t, allowed[key], "unexpected private field %s", key)
	}
	for _, private := range []string{"PRIVATE", "request_id", "token", "model_name", "event_key", "internal_evidence", "raw_log"} {
		assert.NotContains(t, response.Body.String(), private)
	}

	response = promotionStarAPIRequest(engine, http.MethodGet, "/api/promotion-star/overview"+dateRange, token, "", "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var overview struct {
		Data struct {
			Totals promotionStarTotals `json:"totals"`
			Daily  []map[string]any    `json:"daily"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &overview))
	assert.Equal(t, "125", overview.Data.Totals.WalletConsumption)
	assert.Equal(t, "15.625", overview.Data.Totals.CommissionNet)
	require.Len(t, overview.Data.Daily, 1)
	assert.Equal(t, "2026-11-20", overview.Data.Daily[0]["date"])

	for _, query := range []string{"user_id=1", "inviter_id=1", "invitee_id=1", "p=-1", "page_size=0", "page_size=101", "p=1&p=2", "start_date=2026-13-01", "start_date=2025-01-01&end_date=2026-11-20"} {
		response := promotionStarAPIRequest(engine, http.MethodGet, "/api/promotion-star/ledger?"+query, token, "", "")
		assert.Equal(t, http.StatusBadRequest, response.Code, query)
	}
	for _, path := range []string{"overview", "invitees", "ledger"} {
		assert.Equal(t, http.StatusForbidden, promotionStarAPIRequest(engine, http.MethodGet, "/api/promotion-star/"+path, adminToken, "", "").Code, "admin role alone grants no self identity")
		assert.Equal(t, http.StatusUnauthorized, promotionStarAPIRequest(engine, http.MethodGet, "/api/promotion-star/"+path, "", "", "").Code)
	}
	assert.Equal(t, http.StatusForbidden, promotionStarAPIRequest(engine, http.MethodGet, "/api/promotion-star/admin/profiles", token, "", "").Code)
	assert.Equal(t, http.StatusOK, promotionStarAPIRequest(engine, http.MethodGet, fmt.Sprintf("/api/promotion-star/admin/profiles/%d/overview%s", promoter.Id, dateRange), adminToken, "", "").Code)

	self := buildSelfUserData(promoter)
	assert.Equal(t, true, self["promotion_star_enabled"])
	assert.Equal(t, common.RoleCommonUser, self["role"])
	require.NoError(t, model.DB.Model(&model.PromotionStarProfile{}).Where("user_id = ?", promoter.Id).Update("status", model.PromotionStarStatusSuspended).Error)
	assert.Equal(t, false, buildSelfUserData(promoter)["promotion_star_enabled"])
	for _, path := range []string{"overview", "invitees", "ledger"} {
		assert.Equal(t, http.StatusForbidden, promotionStarAPIRequest(engine, http.MethodGet, "/api/promotion-star/"+path, token, "", "").Code)
	}
	require.NoError(t, model.DB.Model(promoter).Update("status", common.UserStatusDisabled).Error)
	assert.Equal(t, http.StatusUnauthorized, promotionStarAPIRequest(engine, http.MethodGet, "/api/promotion-star/overview", token, "", "").Code)
}

func TestPromotionStarAPIProofBindingAndSessionInvalidation(t *testing.T) {
	engine := setupPromotionStarAPI(t)
	_, identity, adminToken := promotionStarAPIUser(t, common.RoleAdminUser, 0)
	target, _, oldToken := promotionStarAPIUser(t, common.RoleCommonUser, 0)
	other, _, _ := promotionStarAPIUser(t, common.RoleCommonUser, 0)
	path := fmt.Sprintf("/api/promotion-star/admin/profiles/%d", target.Id)
	body := `{"rate_bps":1250,"reason":"Manual grant"}`
	response := promotionStarAPIRequest(engine, http.MethodPost, path+"/grant", adminToken, "", body)
	assert.Equal(t, http.StatusForbidden, response.Code)
	assert.Contains(t, response.Body.String(), "SECURITY_PROOF_REQUIRED")
	context := service.PromotionStarRateContext{UserID: target.Id, RateBPS: 1250, Reason: "Manual grant"}
	proof := promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarGrant, context)
	for _, contentType := range []string{"application/x-www-form-urlencoded", "text/plain"} {
		request := httptest.NewRequest(http.MethodPost, path+"/grant", strings.NewReader(body))
		request.Header.Set("Content-Type", contentType)
		request.Header.Set("Authorization", "Bearer "+adminToken)
		request.Header.Set("X-Security-Proof", proof)
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, request)
		assert.Equal(t, http.StatusBadRequest, response.Code, "simple request media types cannot perform mutations")
	}
	cookieOnly := httptest.NewRequest(http.MethodPost, path+"/grant", strings.NewReader(body))
	cookieOnly.Header.Set("Content-Type", "application/json")
	cookieOnly.AddCookie(&http.Cookie{Name: service.RefreshCookieName, Value: "unusable-cookie"})
	cookieOnly.Header.Set("X-Security-Proof", proof)
	cookieResponse := httptest.NewRecorder()
	engine.ServeHTTP(cookieResponse, cookieOnly)
	assert.Equal(t, http.StatusUnauthorized, cookieResponse.Code, "ambient cookies cannot authorize Promotion Star writes")
	for _, attempt := range []struct{ path, body string }{
		{fmt.Sprintf("/api/promotion-star/admin/profiles/%d/grant", other.Id), body},
		{path + "/grant", `{"rate_bps":9999,"reason":"Manual grant"}`},
		{path + "/grant", `{"rate_bps":1250,"reason":"Changed reason"}`},
	} {
		response := promotionStarAPIRequest(engine, http.MethodPost, attempt.path, adminToken, proof, attempt.body)
		assert.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
		assert.Contains(t, response.Body.String(), "SECURITY_PROOF_CONTEXT_MISMATCH")
	}
	for _, invalid := range []string{`{"reason":"Manual grant"}`, `{"rate_bps":null,"reason":"Manual grant"}`, `{"rate_bps":10001,"reason":"Manual grant"}`, `{"rate_bps":1250,"reason":"Manual grant","user_id":1}`, `{"rate_bps":1250,"reason":"Manual grant","operator_id":1}`} {
		assert.Equal(t, http.StatusBadRequest, promotionStarAPIRequest(engine, http.MethodPost, path+"/grant", adminToken, proof, invalid).Code, invalid)
	}
	response = promotionStarAPIRequest(engine, http.MethodPost, path+"/grant", adminToken, proof, body)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Equal(t, http.StatusForbidden, promotionStarAPIRequest(engine, http.MethodPost, path+"/grant", adminToken, proof, body).Code)
	stored, err := model.GetUserById(target.Id, false)
	require.NoError(t, err)
	assert.Equal(t, common.RoleCommonUser, stored.Role)
	assert.EqualValues(t, 2, stored.AuthVersion)
	assert.Equal(t, http.StatusUnauthorized, promotionStarAPIRequest(engine, http.MethodGet, "/api/promotion-star/overview", oldToken, "", "").Code)
	_, activeToken := promotionStarAPISession(t, target.Id)
	assert.Equal(t, http.StatusOK, promotionStarAPIRequest(engine, http.MethodGet, "/api/promotion-star/overview", activeToken, "", "").Code)

	rateContext := service.PromotionStarRateContext{UserID: target.Id, RateBPS: 0, Reason: "Zero rate"}
	rateProof := promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarRate, rateContext)
	wrongScope := promotionStarAPIRequest(engine, http.MethodPost, path+"/suspend", adminToken, rateProof, `{"reason":"Zero rate"}`)
	assert.Equal(t, http.StatusForbidden, wrongScope.Code)
	assert.Contains(t, wrongScope.Body.String(), "SECURITY_PROOF_SCOPE_MISMATCH")
	response = promotionStarAPIRequest(engine, http.MethodPatch, path+"/rate", adminToken, rateProof, `{"rate_bps":0,"reason":"Zero rate"}`)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Contains(t, promotionStarAPIRequest(engine, http.MethodPatch, path+"/rate", adminToken, rateProof, `{"rate_bps":0,"reason":"Zero rate"}`).Body.String(), "SECURITY_PROOF_CONSUMED")
	suspendProof := promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarSuspend, service.PromotionStarSuspendContext{UserID: target.Id, Reason: "Suspend access"})
	response = promotionStarAPIRequest(engine, http.MethodPost, path+"/suspend", adminToken, suspendProof, `{"reason":"Suspend access"}`)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Equal(t, http.StatusUnauthorized, promotionStarAPIRequest(engine, http.MethodGet, "/api/promotion-star/ledger", activeToken, "", "").Code)
	_, suspendedToken := promotionStarAPISession(t, target.Id)
	assert.Equal(t, http.StatusForbidden, promotionStarAPIRequest(engine, http.MethodGet, "/api/promotion-star/ledger", suspendedToken, "", "").Code)

	expired := promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarGrant, context)
	require.NoError(t, model.DB.Model(&model.AuthFlow{}).Where("user_id = ? AND consumed_at IS NULL", identity.UserID).Update("expires_at", time.Now().Add(-time.Minute)).Error)
	response = promotionStarAPIRequest(engine, http.MethodPost, path+"/grant", adminToken, expired, body)
	assert.Equal(t, http.StatusForbidden, response.Code)
	assert.Contains(t, response.Body.String(), "SECURITY_PROOF_EXPIRED")
}

func TestPromotionStarAPIDeniesTokensAndStaleAdministrator(t *testing.T) {
	engine := setupPromotionStarAPI(t)
	admin, identity, token := promotionStarAPIUser(t, common.RoleAdminUser, 0)
	target, _, _ := promotionStarAPIUser(t, common.RoleCommonUser, 0)
	raw := model.AccessTokenPrefix + fmt.Sprintf("promotion-star-token-%d", admin.Id)
	pat := &model.UserAccessToken{UserId: admin.Id, Name: "Admin token", TokenHash: model.AccessTokenFingerprint(raw), TokenHint: "star"}
	require.NoError(t, pat.SetScopes([]string{"user:write", "user:read", "wallet:read", "wallet:write"}))
	require.NoError(t, model.DB.Create(pat).Error)
	legacy := fmt.Sprintf("promotion-star-legacy-%d", admin.Id)
	require.NoError(t, model.DB.Model(admin).Update("access_token", legacy).Error)
	for _, credential := range []string{raw, legacy} {
		for _, path := range []string{"/api/promotion-star/overview", "/api/promotion-star/admin/profiles", "/api/promotion-star/admin/review-events",
			fmt.Sprintf("/api/promotion-star/admin/profiles/%d/events", target.Id), fmt.Sprintf("/api/promotion-star/admin/profiles/%d/auto-review", target.Id),
			"/api/promotion-star/admin/review-batches/1", "/api/promotion-star/admin/records?record=abc"} {
			response := promotionStarAPIRequest(engine, http.MethodGet, path, credential, "", "")
			assert.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
			assert.Contains(t, response.Body.String(), "AUTH_SESSION_REQUIRED")
		}
	}
	patIdentity := service.AuthIdentity{UserID: admin.Id, SessionID: model.AccessTokenSessionID(pat.Id), UserAuthVersion: admin.AuthVersion, SessionVersion: model.AccessTokenSessionVersion}
	for _, scope := range []string{service.VerificationScopePromotionStarGrant, service.VerificationScopePromotionStarReviewBatch, service.VerificationScopePromotionStarAutoReview} {
		_, err := service.GetVerificationRequirements(patIdentity, scope)
		assert.ErrorIs(t, err, service.ErrVerificationForbidden, scope)
	}
	context := service.PromotionStarRateContext{UserID: target.Id, RateBPS: 1000, Reason: "Concurrent demotion"}
	proof := promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarGrant, context)
	payload, err := common.Marshal(context)
	require.NoError(t, err)
	authorization, err := service.ConsumeOperationProof(proof, identity, service.VerificationOperation{Scope: service.VerificationScopePromotionStarGrant, Context: payload})
	require.NoError(t, err)
	// Even if a concurrent caller did not bump AuthVersion, the write rechecks
	// the authoritative role under its transaction rather than trusting Gin.
	require.NoError(t, model.DB.Model(admin).Update("role", common.RoleCommonUser).Error)
	_, err = model.SetPromotionStarProfileForAdmin(authorization, "grant", model.PromotionStarProfileInput{UserID: target.Id, RateBPS: 1000, Reason: context.Reason})
	assert.ErrorIs(t, err, model.ErrPromotionStarForbidden)
	assert.Equal(t, http.StatusForbidden, promotionStarAPIRequest(engine, http.MethodGet, "/api/promotion-star/admin/profiles", token, "", "").Code)
	_, err = service.GetVerificationRequirements(identity, service.VerificationScopePromotionStarGrant)
	assert.ErrorIs(t, err, service.ErrVerificationForbidden)
}

func TestPromotionStarAPIAdjustmentAndReviewProofs(t *testing.T) {
	engine := setupPromotionStarAPI(t)
	admin, identity, token := promotionStarAPIUser(t, common.RoleAdminUser, 0)
	promoter, _, promoterToken := promotionStarAPIUser(t, common.RoleCommonUser, 0)
	invitee, _, _ := promotionStarAPIUser(t, common.RoleCommonUser, promoter.Id)
	at := time.Now().Add(-time.Minute).UnixMilli()
	_, err := model.SetPromotionStarProfile(model.PromotionStarProfileInput{UserID: promoter.Id, Status: model.PromotionStarStatusActive,
		RateBPS: 1000, EffectiveAtMS: at - 1000, OperatorID: admin.Id, Reason: "Manual grant"})
	require.NoError(t, err)
	path := fmt.Sprintf("/api/promotion-star/admin/profiles/%d/adjustments", promoter.Id)
	context := service.PromotionStarAdjustmentContext{UserID: promoter.Id, CommissionQuota: "-0.0125", Reason: "Public correction", Evidence: "PRIVATE reconciliation reference", IdempotencyKey: "correction-one"}
	body := `{"commission_quota":"-0.0125","reason":"Public correction","evidence":"PRIVATE reconciliation reference","idempotency_key":"correction-one"}`
	proof := promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarAdjust, context)
	for _, replacement := range []struct{ old, next string }{{"-0.0125", "1"}, {"Public correction", "Other correction"}, {"PRIVATE reconciliation reference", "Other reference"}, {"correction-one", "correction-two"}} {
		response := promotionStarAPIRequest(engine, http.MethodPost, path, token, proof, strings.Replace(body, replacement.old, replacement.next, 1))
		assert.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
		assert.Contains(t, response.Body.String(), "SECURITY_PROOF_CONTEXT_MISMATCH")
	}
	for _, amount := range []string{"0", "1e12", "1.12345", "9007199254740992", "NaN"} {
		response := promotionStarAPIRequest(engine, http.MethodPost, path, token, proof, strings.Replace(body, "-0.0125", amount, 1))
		assert.Equal(t, http.StatusBadRequest, response.Code, amount)
	}
	response := promotionStarAPIRequest(engine, http.MethodPost, path, token, proof, body)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Contains(t, promotionStarAPIRequest(engine, http.MethodPost, path, token, proof, body).Body.String(), "SECURITY_PROOF_CONSUMED")
	retryProof := promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarAdjust, context)
	response = promotionStarAPIRequest(engine, http.MethodPost, path, token, retryProof, body)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var count int64
	require.NoError(t, model.DB.Model(&model.PromotionStarLedgerEntry{}).Where("user_id = ? AND kind = ?", promoter.Id, model.PromotionStarKindAdjustment).Count(&count).Error)
	assert.EqualValues(t, 1, count, "new proof for same idempotency key cannot duplicate correction")
	response = promotionStarAPIRequest(engine, http.MethodGet, "/api/promotion-star/ledger", promoterToken, "", "")
	require.Equal(t, http.StatusOK, response.Code)
	assert.Contains(t, response.Body.String(), "Public correction")
	assert.NotContains(t, response.Body.String(), "PRIVATE")

	var events []*model.PromotionStarEvent
	for _, input := range []model.PromotionStarEventInput{
		{EventKey: fmt.Sprintf("api-review-%d", promoter.Id), State: model.PromotionStarEventReview, Quota: "100", SettledAtMS: at, InternalEvidence: "PRIVATE funding reference"},
		{EventKey: fmt.Sprintf("api-provisional-%d", promoter.Id), State: model.PromotionStarEventProvisional, Quota: "100", InternalEvidence: "PRIVATE pending intent"},
		{EventKey: fmt.Sprintf("api-realtime-%d", promoter.Id), State: model.PromotionStarEventReview, Quota: "100", SettledAtMS: at, InternalEvidence: "Realtime wallet debits require reconciliation"},
	} {
		input.UserID, input.Kind, input.Source = invitee.Id, model.PromotionStarKindConsumption, model.PromotionStarSourceWalletUsage
		event, err := model.RecordPromotionStarEvent(nil, input)
		require.NoError(t, err)
		events = append(events, event)
	}
	resolvePath := fmt.Sprintf("/api/promotion-star/admin/review-events/%d/resolve", events[0].ID)
	reviewContext := service.PromotionStarReviewContext{EventKey: events[0].EventKey, State: "pending", Reason: "Verified final wallet debit",
		ExpectedUpdatedAtMS: events[0].UpdatedAtMS, ExpectedQuota: events[0].Quota, ExpectedSettledAtMS: events[0].SettledAtMS}
	reviewProof := promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarReview, reviewContext)
	reviewBody := fmt.Sprintf(`{"state":"pending","reason":"Verified final wallet debit","expected_updated_at_ms":%d,"expected_quota":"%s","expected_settled_at_ms":%d}`, events[0].UpdatedAtMS, events[0].Quota, events[0].SettledAtMS)
	response = promotionStarAPIRequest(engine, http.MethodPost, fmt.Sprintf("/api/promotion-star/admin/review-events/%d/resolve", events[1].ID), token, reviewProof, reviewBody)
	assert.Equal(t, http.StatusForbidden, response.Code)
	assert.Contains(t, response.Body.String(), "SECURITY_PROOF_CONTEXT_MISMATCH")
	response = promotionStarAPIRequest(engine, http.MethodPost, resolvePath, token, reviewProof, strings.Replace(reviewBody, "pending", "ignored", 1))
	assert.Equal(t, http.StatusForbidden, response.Code)
	for _, mutation := range []struct {
		name, column string
		value        any
	}{
		{"newer snapshot", "updated_at_ms", events[0].UpdatedAtMS + 1},
		{"same-clock amount change", "quota", "101"},
		{"same-clock settlement change", "settled_at_ms", events[0].SettledAtMS + 1},
	} {
		proof := promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarReview, reviewContext)
		require.NoError(t, model.DB.Model(&model.PromotionStarEvent{}).Where("id = ?", events[0].ID).Update(mutation.column, mutation.value).Error)
		response := promotionStarAPIRequest(engine, http.MethodPost, resolvePath, token, proof, reviewBody)
		assert.Equal(t, http.StatusConflict, response.Code, mutation.name)
		assert.Contains(t, response.Body.String(), "PROMOTION_STAR_CONFLICT")
		require.NoError(t, model.DB.Model(&model.PromotionStarEvent{}).Where("id = ?", events[0].ID).Updates(map[string]any{
			"updated_at_ms": events[0].UpdatedAtMS, "quota": events[0].Quota, "settled_at_ms": events[0].SettledAtMS,
		}).Error)
	}
	response = promotionStarAPIRequest(engine, http.MethodPost, resolvePath, token, reviewProof, reviewBody)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Contains(t, promotionStarAPIRequest(engine, http.MethodPost, resolvePath, token, reviewProof, reviewBody).Body.String(), "SECURITY_PROOF_CONSUMED")
	stored, err := model.GetPromotionStarEventByID(events[0].ID)
	require.NoError(t, err)
	assert.Equal(t, "100", stored.Quota)
	assert.Equal(t, at, stored.SettledAtMS)
	assert.Contains(t, stored.InternalEvidence, "PRIVATE funding reference")
	assert.Contains(t, stored.InternalEvidence, fmt.Sprintf("Administrator %d", admin.Id))
	for _, event := range events[1:] {
		context := service.PromotionStarReviewContext{EventKey: event.EventKey, State: "pending", Reason: "Cannot establish final amount",
			ExpectedUpdatedAtMS: event.UpdatedAtMS, ExpectedQuota: event.Quota, ExpectedSettledAtMS: event.SettledAtMS}
		proof := promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarReview, context)
		body := fmt.Sprintf(`{"state":"pending","reason":"Cannot establish final amount","expected_updated_at_ms":%d,"expected_quota":"%s","expected_settled_at_ms":%d}`, event.UpdatedAtMS, event.Quota, event.SettledAtMS)
		response := promotionStarAPIRequest(engine, http.MethodPost, fmt.Sprintf("/api/promotion-star/admin/review-events/%d/resolve", event.ID), token, proof, body)
		assert.Equal(t, http.StatusBadRequest, response.Code, "unknown settlement time and realtime debit mismatch cannot be approved")
	}
	contextIgnored := service.PromotionStarReviewContext{EventKey: events[1].EventKey, State: "ignored", Reason: "Confirmed no billable wallet debit",
		ExpectedUpdatedAtMS: events[1].UpdatedAtMS, ExpectedQuota: events[1].Quota, ExpectedSettledAtMS: events[1].SettledAtMS}
	ignoredProof := promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarReview, contextIgnored)
	ignoredBody := fmt.Sprintf(`{"state":"ignored","reason":"Confirmed no billable wallet debit","expected_updated_at_ms":%d,"expected_quota":"%s","expected_settled_at_ms":%d}`, events[1].UpdatedAtMS, events[1].Quota, events[1].SettledAtMS)
	response = promotionStarAPIRequest(engine, http.MethodPost, fmt.Sprintf("/api/promotion-star/admin/review-events/%d/resolve", events[1].ID), token, ignoredProof, ignoredBody)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	response = promotionStarAPIRequest(engine, http.MethodGet, "/api/promotion-star/admin/review-events?page_size=100", token, "", "")
	require.Equal(t, http.StatusOK, response.Code)
	var queue struct {
		Data struct {
			Items []struct {
				model.PromotionStarAdminEvent
				CanConfirm bool `json:"can_confirm"`
			} `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &queue))
	for _, event := range queue.Data.Items {
		assert.Contains(t, []string{model.PromotionStarEventProvisional, model.PromotionStarEventReview}, event.State)
		if event.ID == events[2].ID {
			assert.False(t, event.CanConfirm, "realtime discrepancy is never confirmable")
			assert.Equal(t, model.PromotionStarReviewRealtime, event.ReviewReason)
		}
	}
	var audits []model.AuditLog
	require.NoError(t, model.LOG_DB.Where("user_id = ?", admin.Id).Find(&audits).Error)
	require.NotEmpty(t, audits)
	encoded, err := common.Marshal(audits)
	require.NoError(t, err)
	for _, secret := range []string{proof, retryProof, reviewProof, ignoredProof, "promotion-star-test-password", "PRIVATE reconciliation reference"} {
		assert.NotContains(t, string(encoded), secret, "audit must only contain non-secret operation metadata")
	}

	// The promotion star view reads individual events, including resolved
	// reviews, without exposing private settlement evidence.
	require.NoError(t, model.ProcessPromotionStarEvents(100))
	viewRecord := fmt.Sprintf("view-check-%d", promoter.Id)
	_, err = model.RecordPromotionStarEvent(nil, model.PromotionStarEventInput{EventKey: "request:" + viewRecord, Kind: model.PromotionStarKindConsumption,
		Source: model.PromotionStarSourceWalletUsage, UserID: invitee.Id, Quota: "80", SettledAtMS: at, State: model.PromotionStarEventPending})
	require.NoError(t, err)
	require.NoError(t, model.ProcessPromotionStarEvents(100))
	today := time.UnixMilli(at).In(time.FixedZone("Asia/Shanghai", 8*60*60)).Format(time.DateOnly)
	viewPath := fmt.Sprintf("/api/promotion-star/admin/profiles/%d", promoter.Id)
	dateRange := "start_date=" + today + "&end_date=" + today
	response = promotionStarAPIRequest(engine, http.MethodGet, viewPath+"/events?page_size=100&"+dateRange, token, "", "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.NotContains(t, response.Body.String(), "PRIVATE")
	var details struct {
		Data struct {
			Items []model.PromotionStarReconciliationEvent `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &details))
	byID := map[int64]model.PromotionStarReconciliationEvent{}
	for _, row := range details.Data.Items {
		byID[row.ID] = row
	}
	assert.Equal(t, "admin_confirmed", byID[events[0].ID].Reason)
	assert.Equal(t, model.PromotionStarEventProcessed, byID[events[0].ID].State)
	assert.Equal(t, "Verified final wallet debit", byID[events[0].ID].ResolutionReason)
	assert.Equal(t, admin.Username, byID[events[0].ID].ResolvedByUsername)
	assert.Equal(t, "admin_excluded", byID[events[1].ID].Reason)
	assert.Equal(t, "realtime", byID[events[2].ID].Reason)
	assert.Equal(t, invitee.Username, byID[events[2].ID].InviteeUsername)

	response = promotionStarAPIRequest(engine, http.MethodGet, viewPath+"/events?record="+viewRecord+"&"+dateRange, token, "", "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Contains(t, response.Body.String(), `"record_id":"`+viewRecord+`"`)
	response = promotionStarAPIRequest(engine, http.MethodGet, "/api/promotion-star/admin/records?record="+viewRecord, token, "", "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var lookup struct {
		Data struct {
			Items []model.PromotionStarReconciliationEvent `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &lookup))
	require.Len(t, lookup.Data.Items, 1)
	assert.Equal(t, promoter.Id, lookup.Data.Items[0].PromoterUserID)
	assert.True(t, lookup.Data.Items[0].PromoterHasProfile)

	response = promotionStarAPIRequest(engine, http.MethodGet, viewPath+"/reconciliation?"+dateRange, token, "", "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var reconciliation struct {
		Data struct {
			Details    promotionStarReconciliationTotals `json:"details"`
			Mismatched []string                          `json:"mismatched"`
			Stable     bool                              `json:"stable"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &reconciliation))
	assert.Empty(t, reconciliation.Data.Mismatched)
	assert.True(t, reconciliation.Data.Stable)
	assert.Equal(t, "180", reconciliation.Data.Details.WalletConsumption, "confirmed review and direct consumption")
	assert.Equal(t, "18", reconciliation.Data.Details.CommissionEarned)
	assert.Equal(t, "0", reconciliation.Data.Details.CommissionReversed)
	// Equal errors in commission and reversal must not hide behind their net.
	for _, row := range []model.PromotionStarDaily{
		{BucketHash: fmt.Sprintf("%064x", promoter.Id*2), UserID: promoter.Id, Day: today, Kind: model.PromotionStarKindConsumption, Source: model.PromotionStarSourceWalletUsage, BasisQuota: "0", CommissionQuota: "1"},
		{BucketHash: fmt.Sprintf("%064x", promoter.Id*2+1), UserID: promoter.Id, Day: today, Kind: model.PromotionStarKindRefund, Source: model.PromotionStarSourceWalletUsage, BasisQuota: "0", CommissionQuota: "-1"},
	} {
		require.NoError(t, model.DB.Create(&row).Error)
	}
	response = promotionStarAPIRequest(engine, http.MethodGet, viewPath+"/reconciliation?"+dateRange, token, "", "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &reconciliation))
	assert.ElementsMatch(t, []string{"commission_earned", "commission_reversed"}, reconciliation.Data.Mismatched)
	response = promotionStarAPIRequest(engine, http.MethodGet, viewPath+"/adjustments?"+dateRange, token, "", "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Contains(t, response.Body.String(), "PRIVATE reconciliation reference", "adjustment evidence is visible to administrators")

	response = promotionStarAPIRequest(engine, http.MethodGet, "/api/promotion-star/admin/profiles", token, "", "")
	require.Equal(t, http.StatusOK, response.Code)
	assert.Contains(t, response.Body.String(), `"username":"`+promoter.Username+`"`)
	response = promotionStarAPIRequest(engine, http.MethodGet, viewPath, token, "", "")
	require.Equal(t, http.StatusOK, response.Code)
	assert.Contains(t, response.Body.String(), `"user_deleted":false`)
	response = promotionStarAPIRequest(engine, http.MethodGet, fmt.Sprintf("/api/promotion-star/admin/review-events?user_id=%d", invitee.Id), token, "", "")
	require.Equal(t, http.StatusOK, response.Code)
	assert.Contains(t, response.Body.String(), `"total":0`, "review queue filters by promoter")
	for _, query := range []string{"/events?record=%20", "/events?kind=adjustment", "/events?state=done", "/events?user_id=1", "/events?invitee_user_id=0", "/reconciliation?p=1&start_date=2026-01-01&end_date=2026-01-01&x=1"} {
		assert.Equal(t, http.StatusBadRequest, promotionStarAPIRequest(engine, http.MethodGet, viewPath+query, token, "", "").Code, query)
	}
	assert.Equal(t, http.StatusBadRequest, promotionStarAPIRequest(engine, http.MethodGet, "/api/promotion-star/admin/records", token, "", "").Code)
	for _, path := range []string{viewPath + "/events", viewPath + "/adjustments", viewPath + "/reconciliation", "/api/promotion-star/admin/records?record=" + viewRecord} {
		assert.Equal(t, http.StatusForbidden, promotionStarAPIRequest(engine, http.MethodGet, path, promoterToken, "", "").Code, "promoters cannot read reconciliation details: %s", path)
	}
}

func TestPromotionStarAPIRequiresEnrolledFactor(t *testing.T) {
	setupPromotionStarAPI(t)
	admin, identity, _ := promotionStarAPIUser(t, common.RoleAdminUser, 0)
	target, _, _ := promotionStarAPIUser(t, common.RoleCommonUser, 0)
	require.NoError(t, model.DB.Create(&model.TwoFA{UserId: admin.Id, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true}).Error)
	for _, input := range []struct {
		scope   string
		context any
	}{
		{service.VerificationScopePromotionStarGrant, service.PromotionStarRateContext{UserID: target.Id, RateBPS: 1000, Reason: "Manual grant"}},
		{service.VerificationScopePromotionStarReviewBatch, service.PromotionStarReviewBatchContext{BatchID: 1, SnapshotHash: strings.Repeat("a", 64), Action: "confirm", Reason: "Manual review"}},
		{service.VerificationScopePromotionStarAutoReview, service.PromotionStarAutoReviewContext{UserID: target.Id, Enabled: true, ExpectedVersion: 0, Reason: "Enable verified receipts"}},
	} {
		payload, err := common.Marshal(input.context)
		require.NoError(t, err)
		_, err = service.VerifySecurityInput(identity, service.VerificationInput{Scope: input.scope,
			Context: payload, Method: service.VerificationMethodPassword, Password: "promotion-star-test-password"})
		assert.ErrorIs(t, err, service.ErrProofMethod, "enrolled MFA cannot be bypassed using the password fallback: %s", input.scope)
	}
}

func promotionStarAPIBatchPage(t *testing.T, response *httptest.ResponseRecorder) model.PromotionStarReviewBatchPage {
	t.Helper()
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var envelope struct {
		Data model.PromotionStarReviewBatchPage `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &envelope))
	require.Positive(t, envelope.Data.Batch.ID, response.Body.String())
	return envelope.Data
}

func TestPromotionStarReviewBatchSnapshotAndProofSecurity(t *testing.T) {
	engine := setupPromotionStarAPI(t)
	admin, identity, token := promotionStarAPIUser(t, common.RoleAdminUser, 0)
	_, _, otherToken := promotionStarAPIUser(t, common.RoleAdminUser, 0)
	promoter, _, _ := promotionStarAPIUser(t, common.RoleCommonUser, 0)
	invitee, _, _ := promotionStarAPIUser(t, common.RoleCommonUser, promoter.Id)
	at := time.Date(2020, 1, 2, 12, 0, 0, 0, time.UTC).UnixMilli()
	_, err := model.SetPromotionStarProfile(model.PromotionStarProfileInput{UserID: promoter.Id, Status: model.PromotionStarStatusActive,
		RateBPS: 1000, EffectiveAtMS: at - 1, OperatorID: admin.Id, Reason: "Historical profile"})
	require.NoError(t, err)
	var events []*model.PromotionStarEvent
	for i, input := range []model.PromotionStarEventInput{
		{State: model.PromotionStarEventReview, Quota: "100", SettledAtMS: at, InternalEvidence: model.PromotionStarEvidenceBatchUpdate},
		{State: model.PromotionStarEventReview, Quota: "20", SettledAtMS: at, InternalEvidence: model.PromotionStarReviewRealtime},
		{State: model.PromotionStarEventProvisional, Quota: "30", InternalEvidence: "PRIVATE unknown settlement"},
		{State: model.PromotionStarEventReview, Quota: "40", SettledAtMS: at, InternalEvidence: model.PromotionStarEvidenceSettlementUnconfirmed},
	} {
		input.EventKey, input.UserID = fmt.Sprintf("batch-snapshot-%d-%d", promoter.Id, i), invitee.Id
		input.Kind, input.Source = model.PromotionStarKindConsumption, model.PromotionStarSourceWalletUsage
		event, err := model.RecordPromotionStarEvent(nil, input)
		require.NoError(t, err)
		events = append(events, event)
	}
	// Both preview and list share the exact history/filter semantics.
	path := fmt.Sprintf("/api/promotion-star/admin/review-events?user_id=%d&invitee_user_id=%d&start_date=2020-01-02&end_date=2020-01-02&kind=consumption&source=wallet_usage&reason=batch_update&state=review", promoter.Id, invitee.Id)
	response := promotionStarAPIRequest(engine, http.MethodGet, path, token, "", "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Contains(t, response.Body.String(), `"total":1`)
	assert.Contains(t, response.Body.String(), events[0].EventKey)
	for _, invalid := range []string{"state=pending", "reason=translated", "reason=other", "kind=adjustment", "invitee_user_id=0", "start_date=2020-01-02", "start_date=2018-01-01&end_date=2020-01-01", "source=private", "user_id=1&user_id=2", "event_id=1"} {
		assert.Equal(t, http.StatusBadRequest, promotionStarAPIRequest(engine, http.MethodGet, "/api/promotion-star/admin/review-events?"+invalid, token, "", "").Code, invalid)
	}
	previewBody := fmt.Sprintf(`{"selection":"filter","filters":{"user_id":%d},"action":"confirm","reason":"Verify frozen historical debits"}`, promoter.Id)
	response = promotionStarAPIRequest(engine, http.MethodPost, "/api/promotion-star/admin/review-batches/preview", token, "", previewBody)
	preview := promotionStarAPIBatchPage(t, response)
	assert.Equal(t, model.PromotionStarReviewBatchPreview, preview.Batch.Status)
	assert.Equal(t, 4, preview.Batch.Total)
	assert.Equal(t, 2, preview.Batch.EligibleCount)
	assert.Equal(t, 2, preview.Batch.IneligibleCount)
	assert.Equal(t, "190", preview.Batch.ConsumptionQuota, "selected totals include ineligible snapshots")
	assert.Equal(t, "0", preview.Batch.RefundQuota)
	assert.InDelta(t, time.Now().Add(10*time.Minute).UnixMilli(), preview.Batch.ExpiresAtMS, 5000)
	assert.NotContains(t, response.Body.String(), "PRIVATE")
	for _, private := range []string{"session_id", "proof_id", "evidence_hash", "internal_evidence"} {
		assert.NotContains(t, response.Body.String(), private)
	}
	for _, event := range events {
		stored, err := model.GetPromotionStarEventByID(event.ID)
		require.NoError(t, err)
		assert.Equal(t, event.State, stored.State, "preview cannot finalize events")
	}
	batchPath := fmt.Sprintf("/api/promotion-star/admin/review-batches/%d", preview.Batch.ID)
	_, secondSession := promotionStarAPISession(t, admin.Id)
	for _, accessToken := range []string{otherToken, secondSession} {
		response := promotionStarAPIRequest(engine, http.MethodGet, batchPath, accessToken, "", "")
		assert.Equal(t, http.StatusForbidden, response.Code, "batch ownership is bound to both actor and browser session")
		var denied map[string]any
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &denied))
		assert.Equal(t, "PROMOTION_STAR_BATCH_ACCESS_DENIED", denied["code"])
		assert.Equal(t, "Unauthorized, insufficient privileges", denied["message"])
		assert.NotContains(t, denied, "data", "object access denial must not expose batch data")
		assert.NotContains(t, response.Body.String(), preview.Batch.SnapshotHash)
	}
	response = promotionStarAPIRequest(engine, http.MethodGet, batchPath+"?p=2&page_size=2", token, "", "")
	page := promotionStarAPIBatchPage(t, response)
	assert.Len(t, page.Items, 2)
	assert.Equal(t, preview.Items[2].EventID, page.Items[0].EventID)
	late, err := model.RecordPromotionStarEvent(nil, model.PromotionStarEventInput{EventKey: fmt.Sprintf("batch-late-%d", promoter.Id), UserID: invitee.Id,
		Kind: model.PromotionStarKindConsumption, Source: model.PromotionStarSourceWalletUsage, Quota: "900", State: model.PromotionStarEventReview, SettledAtMS: at})
	require.NoError(t, err)
	require.NoError(t, model.DB.Model(&model.PromotionStarEvent{}).Where("id = ?", events[3].ID).Update("updated_at_ms", events[3].UpdatedAtMS+1).Error)
	context := service.PromotionStarReviewBatchContext{BatchID: preview.Batch.ID, SnapshotHash: preview.Batch.SnapshotHash, Action: preview.Batch.Action, Reason: preview.Batch.Reason}
	body := fmt.Sprintf(`{"snapshot_hash":"%s","action":"confirm","reason":"Verify frozen historical debits"}`, preview.Batch.SnapshotHash)
	assert.Contains(t, promotionStarAPIRequest(engine, http.MethodPost, batchPath+"/execute", token, "", body).Body.String(), "SECURITY_PROOF_REQUIRED")
	proof := promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarReviewBatch, context)
	wrongTarget := promotionStarAPIRequest(engine, http.MethodPost, fmt.Sprintf("/api/promotion-star/admin/review-batches/%d/execute", preview.Batch.ID+1), token, proof, body)
	assert.Equal(t, http.StatusForbidden, wrongTarget.Code)
	assert.Contains(t, wrongTarget.Body.String(), "SECURITY_PROOF_CONTEXT_MISMATCH")
	for _, mutated := range []string{
		strings.Replace(body, `"confirm"`, `"exclude"`, 1),
		strings.Replace(body, "Verify frozen historical debits", "Other reason", 1),
		strings.Replace(body, preview.Batch.SnapshotHash, strings.Repeat("0", 64), 1),
	} {
		response := promotionStarAPIRequest(engine, http.MethodPost, batchPath+"/execute", token, proof, mutated)
		assert.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
		assert.Contains(t, response.Body.String(), "SECURITY_PROOF_CONTEXT_MISMATCH")
	}
	response = promotionStarAPIRequest(engine, http.MethodPost, batchPath+"/execute", secondSession, proof, body)
	assert.Equal(t, http.StatusForbidden, response.Code)
	response = promotionStarAPIRequest(engine, http.MethodPost, batchPath+"/execute", token, proof, body)
	executed := promotionStarAPIBatchPage(t, response)
	assert.Contains(t, response.Body.String(), `"success":true`)
	assert.Equal(t, model.PromotionStarReviewBatchCompleted, executed.Batch.Status)
	assert.Equal(t, 4, executed.Batch.ProcessedCount)
	assert.Equal(t, 1, executed.Batch.SuccessCount)
	assert.Equal(t, 3, executed.Batch.SkipCount)
	assert.Zero(t, executed.Batch.FailCount)
	assert.Zero(t, executed.Batch.RemainingCount)
	assert.Equal(t, preview.Batch.SnapshotHash, executed.Batch.SnapshotHash)
	codes := map[int64]string{}
	for _, item := range executed.Items {
		codes[item.EventID] = item.ResultCode
	}
	assert.Equal(t, "applied", codes[events[0].ID])
	assert.Equal(t, "realtime", codes[events[1].ID])
	assert.Equal(t, "unsettled", codes[events[2].ID])
	assert.Equal(t, "snapshot_changed", codes[events[3].ID])
	assert.Contains(t, promotionStarAPIRequest(engine, http.MethodPost, batchPath+"/execute", token, proof, body).Body.String(), "SECURITY_PROOF_CONSUMED")
	stored, err := model.GetPromotionStarEventByID(late.ID)
	require.NoError(t, err)
	assert.Equal(t, model.PromotionStarEventReview, stored.State, "execution must never rescan mutable filters")
	require.NoError(t, model.ProcessPromotionStarEvents(100))
	var ledgerCount int64
	require.NoError(t, model.DB.Model(&model.PromotionStarLedgerEntry{}).Where("user_id = ?", promoter.Id).Count(&ledgerCount).Error)
	assert.EqualValues(t, 1, ledgerCount)
	freshProof := promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarReviewBatch, context)
	assert.Contains(t, promotionStarAPIRequest(engine, http.MethodPost, batchPath+"/execute", token, freshProof, body).Body.String(), `"success":true`)
	require.NoError(t, model.ProcessPromotionStarEvents(100))
	require.NoError(t, model.DB.Model(&model.PromotionStarLedgerEntry{}).Where("user_id = ?", promoter.Id).Count(&ledgerCount).Error)
	assert.EqualValues(t, 1, ledgerCount, "fresh proofs cannot duplicate a completed batch")
}

func TestPromotionStarReviewBatchRefundPreviewDependencies(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		originalState          string
		selectOriginal         bool
		unsettledOriginal      bool
		noProfile              bool
		processOriginal        bool
		suspendProfile         bool
		priorRefund            string
		refunds                []string
		refundBeforeSettlement bool
		action                 string
		originalReason         string
		reasons                []string
		refundTotal            string
		refunded               string
	}{
		{
			name: "same_batch_cumulative_cap_skips_excess_without_spending_remainder", originalState: model.PromotionStarEventReview, selectOriginal: true,
			refunds: []string{"60", "60", "40"}, reasons: []string{"", "refund_exceeded", ""}, refundTotal: "160", refunded: "100",
		},
		{
			name: "review_original_not_selected", originalState: model.PromotionStarEventReview,
			refunds: []string{"10"}, reasons: []string{"original_unsettled"}, refundTotal: "10", refunded: "0",
		},
		{
			name: "selected_original_has_no_settlement", originalState: model.PromotionStarEventReview, selectOriginal: true, unsettledOriginal: true,
			originalReason: "unsettled", refunds: []string{"10"}, reasons: []string{"original_unsettled"}, refundTotal: "10", refunded: "0",
		},
		{
			name: "pending_original", originalState: model.PromotionStarEventPending,
			refunds: []string{"40"}, reasons: []string{""}, refundTotal: "40", refunded: "40",
		},
		{
			name: "processed_original_keeps_historical_eligibility_after_suspension", originalState: model.PromotionStarEventPending, processOriginal: true, suspendProfile: true, priorRefund: "80",
			refunds: []string{"30", "20"}, reasons: []string{"refund_exceeded", ""}, refundTotal: "50", refunded: "100",
		},
		{
			name: "ignored_original_without_rule", originalState: model.PromotionStarEventIgnored, noProfile: true,
			refunds: []string{"40"}, reasons: []string{""}, refundTotal: "40", refunded: "40",
		},
		{
			name: "same_batch_original_becomes_ignored", originalState: model.PromotionStarEventReview, selectOriginal: true, noProfile: true,
			refunds: []string{"40"}, reasons: []string{""}, refundTotal: "40", refunded: "40",
		},
		{
			name: "refund_precedes_original_settlement", originalState: model.PromotionStarEventPending, refundBeforeSettlement: true,
			refunds: []string{"10"}, reasons: []string{"not_eligible"}, refundTotal: "10", refunded: "0",
		},
		{
			name: "exclude_does_not_require_refund_dependencies", originalState: model.PromotionStarEventReview, refundBeforeSettlement: true, action: model.PromotionStarReviewActionExclude,
			refunds: []string{"150"}, reasons: []string{""}, refundTotal: "150", refunded: "0",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := setupPromotionStarAPI(t)
			admin, identity, token := promotionStarAPIUser(t, common.RoleAdminUser, 0)
			promoter, _, _ := promotionStarAPIUser(t, common.RoleCommonUser, 0)
			invitee, _, _ := promotionStarAPIUser(t, common.RoleCommonUser, promoter.Id)
			at := time.Date(2020, 1, 2, 12, 0, 0, 0, time.UTC).UnixMilli()
			if !tc.noProfile {
				_, err := model.SetPromotionStarProfile(model.PromotionStarProfileInput{UserID: promoter.Id, Status: model.PromotionStarStatusActive,
					RateBPS: 1000, EffectiveAtMS: at - 1, OperatorID: admin.Id, Reason: "Historical review profile"})
				require.NoError(t, err)
			}
			settledAt := at
			if tc.unsettledOriginal {
				settledAt = 0
			}
			original, err := model.RecordPromotionStarEvent(nil, model.PromotionStarEventInput{EventKey: fmt.Sprintf("batch-dependency-original-%d", promoter.Id), UserID: invitee.Id,
				Kind: model.PromotionStarKindConsumption, Source: model.PromotionStarSourceWalletUsage, Quota: "100", State: tc.originalState, SettledAtMS: settledAt})
			require.NoError(t, err)
			if tc.priorRefund != "" {
				_, err := model.RecordPromotionStarEvent(nil, model.PromotionStarEventInput{EventKey: fmt.Sprintf("batch-dependency-prior-%d", promoter.Id), UserID: invitee.Id,
					Kind: model.PromotionStarKindRefund, Source: model.PromotionStarSourceWalletUsage, OriginalEventKey: original.EventKey,
					Quota: tc.priorRefund, State: model.PromotionStarEventPending, SettledAtMS: at + 1})
				require.NoError(t, err)
			}
			if tc.processOriginal {
				require.NoError(t, model.ProcessPromotionStarEvents(100))
			}
			if tc.suspendProfile {
				_, err := model.SetPromotionStarProfile(model.PromotionStarProfileInput{UserID: promoter.Id, Status: model.PromotionStarStatusSuspended,
					RateBPS: 1000, EffectiveAtMS: at + 1, OperatorID: admin.Id, Reason: "Suspend after historical settlement"})
				require.NoError(t, err)
			}
			original, err = model.GetPromotionStarEventByID(original.ID)
			require.NoError(t, err)
			if tc.processOriginal {
				assert.Equal(t, model.PromotionStarEventProcessed, original.State)
			}
			before := map[int64]model.PromotionStarEvent{original.ID: *original}
			var selected []*model.PromotionStarEvent
			var reasons []string
			if tc.selectOriginal {
				selected = append(selected, original)
				reasons = append(reasons, tc.originalReason)
			}
			for i, quota := range tc.refunds {
				refundAt := at + 2 + int64(i)
				if tc.refundBeforeSettlement {
					refundAt = at - 1
				}
				refund, err := model.RecordPromotionStarEvent(nil, model.PromotionStarEventInput{EventKey: fmt.Sprintf("batch-dependency-refund-%d-%d", promoter.Id, i), UserID: invitee.Id,
					Kind: model.PromotionStarKindRefund, Source: model.PromotionStarSourceWalletUsage, OriginalEventKey: original.EventKey,
					Quota: quota, State: model.PromotionStarEventReview, SettledAtMS: refundAt})
				require.NoError(t, err)
				before[refund.ID] = *refund
				selected = append(selected, refund)
				reasons = append(reasons, tc.reasons[i])
			}
			action := tc.action
			if action == "" {
				action = model.PromotionStarReviewActionConfirm
			}
			ids := make([]int64, 0, len(selected))
			for _, event := range selected {
				ids = append(ids, event.ID)
			}
			slices.Reverse(ids)
			payload, err := common.Marshal(map[string]any{"selection": "ids", "event_ids": ids, "action": action, "reason": "Verify refund dependencies"})
			require.NoError(t, err)
			preview := promotionStarAPIBatchPage(t, promotionStarAPIRequest(engine, http.MethodPost, "/api/promotion-star/admin/review-batches/preview", token, "", string(payload)))
			require.Len(t, preview.Items, len(selected))
			eligibleCount := 0
			for i, item := range preview.Items {
				assert.Equal(t, selected[i].ID, item.EventID, "execution order is consumption first, then refund ID, not input order")
				assert.Equal(t, selected[i].State, item.State, "simulation must not overwrite the frozen event state")
				assert.Equal(t, selected[i].Quota, item.Quota)
				assert.Equal(t, reasons[i], item.IneligibleReason)
				assert.Equal(t, reasons[i] == "", item.CanConfirm)
				assert.Equal(t, reasons[i] == "", item.Eligible)
				if reasons[i] == "" {
					eligibleCount++
				}
			}
			assert.Equal(t, eligibleCount, preview.Batch.EligibleCount)
			assert.Equal(t, len(selected)-eligibleCount, preview.Batch.IneligibleCount)
			assert.Equal(t, tc.refundTotal, preview.Batch.RefundQuota, "selected totals include refunds that cannot be confirmed")
			consumptionQuota := "0"
			if tc.selectOriginal {
				consumptionQuota = "100"
			}
			assert.Equal(t, consumptionQuota, preview.Batch.ConsumptionQuota)
			for id, event := range before {
				stored, err := model.GetPromotionStarEventByID(id)
				require.NoError(t, err)
				assert.Equal(t, event, *stored, "preview must not mutate consumption, refund or cumulative accounting facts")
			}
			operationContext := service.PromotionStarReviewBatchContext{BatchID: preview.Batch.ID, SnapshotHash: preview.Batch.SnapshotHash, Action: action, Reason: preview.Batch.Reason}
			proof := promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarReviewBatch, operationContext)
			body, err := common.Marshal(map[string]any{"snapshot_hash": preview.Batch.SnapshotHash, "action": action, "reason": preview.Batch.Reason})
			require.NoError(t, err)
			response := promotionStarAPIRequest(engine, http.MethodPost, fmt.Sprintf("/api/promotion-star/admin/review-batches/%d/execute", preview.Batch.ID), token, proof, string(body))
			result := promotionStarAPIBatchPage(t, response)
			assert.Contains(t, response.Body.String(), `"success":true`, "unchanged dependencies must not produce known per-item failures")
			assert.Equal(t, model.PromotionStarReviewBatchCompleted, result.Batch.Status)
			assert.Equal(t, eligibleCount, result.Batch.SuccessCount)
			assert.Equal(t, len(selected)-eligibleCount, result.Batch.SkipCount)
			assert.Zero(t, result.Batch.FailCount)
			assert.Zero(t, result.Batch.RemainingCount)
			require.Len(t, result.Items, len(selected))
			originalState := original.State
			if tc.selectOriginal && tc.originalReason == "" {
				originalState = model.PromotionStarEventPending
				if action == model.PromotionStarReviewActionExclude || original.RuleID == 0 {
					originalState = model.PromotionStarEventIgnored
				}
			}
			for i, item := range result.Items {
				assert.Equal(t, preview.Items[i].State, item.State)
				assert.Equal(t, preview.Items[i].IneligibleReason, item.IneligibleReason)
				stored, err := model.GetPromotionStarEventByID(item.EventID)
				require.NoError(t, err)
				if reasons[i] != "" {
					assert.Equal(t, model.PromotionStarReviewResultSkip, item.Result)
					assert.Equal(t, reasons[i], item.ResultCode)
					assert.Equal(t, model.PromotionStarEventReview, stored.State)
					assert.NotContains(t, stored.InternalEvidence, "Administrator")
					continue
				}
				assert.Equal(t, model.PromotionStarReviewResultSuccess, item.Result)
				assert.Equal(t, "applied", item.ResultCode)
				state := model.PromotionStarEventPending
				if action == model.PromotionStarReviewActionExclude || originalState == model.PromotionStarEventIgnored {
					state = model.PromotionStarEventIgnored
				}
				assert.Equal(t, state, stored.State)
				assert.Equal(t, state, item.ResultState)
				if stored.Kind == model.PromotionStarKindRefund && state == model.PromotionStarEventIgnored {
					assert.Equal(t, "0", stored.CommissionQuota, "refunds against ignored consumption remain ignored")
				}
			}
			storedOriginal, err := model.GetPromotionStarEventByID(original.ID)
			require.NoError(t, err)
			assert.Equal(t, tc.refunded, storedOriginal.RefundedQuota)
			assert.Equal(t, originalState, storedOriginal.State)
			var storedPromoter model.User
			require.NoError(t, model.DB.First(&storedPromoter, promoter.Id).Error)
			assert.Zero(t, storedPromoter.Quota, "review changes statistical commission facts only, never wallet funds")
		})
	}
}

func TestPromotionStarReviewBatchPartialOutcomesAndResume(t *testing.T) {
	engine := setupPromotionStarAPI(t)
	admin, identity, token := promotionStarAPIUser(t, common.RoleAdminUser, 0)
	promoter, _, _ := promotionStarAPIUser(t, common.RoleCommonUser, 0)
	invitee, _, _ := promotionStarAPIUser(t, common.RoleCommonUser, promoter.Id)
	at := time.Now().Add(-time.Minute).UnixMilli()
	_, err := model.SetPromotionStarProfile(model.PromotionStarProfileInput{UserID: promoter.Id, Status: model.PromotionStarStatusActive,
		RateBPS: 1000, EffectiveAtMS: at - 1, OperatorID: admin.Id, Reason: "Review profile"})
	require.NoError(t, err)
	original, err := model.RecordPromotionStarEvent(nil, model.PromotionStarEventInput{EventKey: fmt.Sprintf("batch-original-%d", promoter.Id), UserID: invitee.Id,
		Kind: model.PromotionStarKindConsumption, Source: model.PromotionStarSourceWalletUsage, Quota: "100", State: model.PromotionStarEventReview, SettledAtMS: at})
	require.NoError(t, err)
	blocked, err := model.RecordPromotionStarEvent(nil, model.PromotionStarEventInput{EventKey: fmt.Sprintf("batch-blocked-%d", promoter.Id), UserID: invitee.Id,
		Kind: model.PromotionStarKindConsumption, Source: model.PromotionStarSourceWalletUsage, Quota: "70", State: model.PromotionStarEventReview, SettledAtMS: at})
	require.NoError(t, err)
	concurrentOriginal, err := model.RecordPromotionStarEvent(nil, model.PromotionStarEventInput{EventKey: fmt.Sprintf("batch-concurrent-original-%d", promoter.Id), UserID: invitee.Id,
		Kind: model.PromotionStarKindConsumption, Source: model.PromotionStarSourceWalletUsage, Quota: "100", State: model.PromotionStarEventPending, SettledAtMS: at})
	require.NoError(t, err)
	var refunds []*model.PromotionStarEvent
	for i, input := range []struct{ original, quota string }{{original.EventKey, "30"}, {original.EventKey, "80"}, {blocked.EventKey, "10"}, {concurrentOriginal.EventKey, "80"}} {
		refund, err := model.RecordPromotionStarEvent(nil, model.PromotionStarEventInput{EventKey: fmt.Sprintf("batch-refund-%d-%d", promoter.Id, i), UserID: invitee.Id,
			Kind: model.PromotionStarKindRefund, Source: model.PromotionStarSourceWalletUsage, OriginalEventKey: input.original, Quota: input.quota, State: model.PromotionStarEventReview, SettledAtMS: at + 1})
		require.NoError(t, err)
		refunds = append(refunds, refund)
	}
	previewBody := fmt.Sprintf(`{"selection":"ids","event_ids":[%d,%d,%d,%d,%d],"action":"confirm","reason":"Verify refunds against frozen original"}`, refunds[3].ID, refunds[2].ID, refunds[1].ID, refunds[0].ID, original.ID)
	preview := promotionStarAPIBatchPage(t, promotionStarAPIRequest(engine, http.MethodPost, "/api/promotion-star/admin/review-batches/preview", token, "", previewBody))
	require.Len(t, preview.Items, 5)
	assert.Equal(t, original.ID, preview.Items[0].EventID, "original consumption must be applied before every selected refund")
	assert.Equal(t, "200", preview.Batch.RefundQuota)
	assert.Equal(t, 3, preview.Batch.EligibleCount)
	assert.Equal(t, 2, preview.Batch.IneligibleCount)
	assert.Equal(t, "refund_exceeded", preview.Items[2].IneligibleReason)
	assert.Equal(t, "original_unsettled", preview.Items[3].IneligibleReason)
	assert.True(t, preview.Items[4].Eligible, "a later refund must fit its original when the preview is created")
	// Another settlement consumes capacity after preview without changing the
	// selected refund's own snapshot. Execution must still validate live totals.
	_, err = model.RecordPromotionStarEvent(nil, model.PromotionStarEventInput{EventKey: fmt.Sprintf("batch-concurrent-capacity-%d", promoter.Id), UserID: invitee.Id,
		Kind: model.PromotionStarKindRefund, Source: model.PromotionStarSourceWalletUsage, OriginalEventKey: concurrentOriginal.EventKey,
		Quota: "30", State: model.PromotionStarEventPending, SettledAtMS: at + 1})
	require.NoError(t, err)
	batchPath := fmt.Sprintf("/api/promotion-star/admin/review-batches/%d", preview.Batch.ID)
	operationContext := service.PromotionStarReviewBatchContext{BatchID: preview.Batch.ID, SnapshotHash: preview.Batch.SnapshotHash, Action: "confirm", Reason: preview.Batch.Reason}
	payload, err := common.Marshal(operationContext)
	require.NoError(t, err)
	proof := promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarReviewBatch, operationContext)
	authorization, err := service.ConsumeOperationProof(proof, identity, service.VerificationOperation{Scope: service.VerificationScopePromotionStarReviewBatch, Context: payload})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	paused, err := model.ExecutePromotionStarReviewBatch(ctx, authorization, model.PromotionStarReviewBatchExecuteInput{
		BatchID: preview.Batch.ID, SnapshotHash: preview.Batch.SnapshotHash, Action: "confirm", Reason: preview.Batch.Reason,
	})
	require.ErrorIs(t, err, context.Canceled)
	require.NotNil(t, paused)
	assert.Equal(t, model.PromotionStarReviewBatchPaused, paused.Batch.Status)
	assert.Positive(t, paused.Batch.AuthorizedAtMS)
	assert.Zero(t, paused.Batch.ProcessedCount)
	assert.Equal(t, 5, paused.Batch.RemainingCount)
	polled := promotionStarAPIBatchPage(t, promotionStarAPIRequest(engine, http.MethodGet, batchPath, token, "", ""))
	assert.Equal(t, paused.Batch.Status, polled.Batch.Status, "the committed authorized checkpoint survives the disconnected request")
	assert.Equal(t, paused.Batch.AuthorizedAtMS, polled.Batch.AuthorizedAtMS)
	assert.Equal(t, paused.Batch.SnapshotHash, polled.Batch.SnapshotHash)
	assert.Equal(t, paused.Batch.RemainingCount, polled.Batch.RemainingCount)
	body := fmt.Sprintf(`{"snapshot_hash":"%s","action":"confirm","reason":"Verify refunds against frozen original"}`, preview.Batch.SnapshotHash)
	assert.Contains(t, promotionStarAPIRequest(engine, http.MethodPost, batchPath+"/execute", token, proof, body).Body.String(), "SECURITY_PROOF_CONSUMED")
	freshProof := promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarReviewBatch, operationContext)
	response := promotionStarAPIRequest(engine, http.MethodPost, batchPath+"/execute", token, freshProof, body)
	result := promotionStarAPIBatchPage(t, response)
	assert.Contains(t, response.Body.String(), `"success":false`, "per-item failures cannot be masked by outer API success")
	assert.Contains(t, response.Body.String(), "PROMOTION_STAR_BATCH_PARTIAL")
	assert.Equal(t, model.PromotionStarReviewBatchCompleted, result.Batch.Status)
	assert.Equal(t, 5, result.Batch.ProcessedCount)
	assert.Equal(t, 2, result.Batch.SuccessCount)
	assert.Equal(t, 2, result.Batch.SkipCount)
	assert.Equal(t, 1, result.Batch.FailCount)
	assert.Zero(t, result.Batch.RemainingCount)
	codes := map[int64]string{}
	for _, item := range result.Items {
		codes[item.EventID] = item.ResultCode
	}
	assert.Equal(t, "applied", codes[original.ID])
	assert.Equal(t, "applied", codes[refunds[0].ID])
	assert.Equal(t, "refund_exceeded", codes[refunds[1].ID])
	assert.Equal(t, "original_unsettled", codes[refunds[2].ID])
	assert.Equal(t, "refund_exceeded", codes[refunds[3].ID])
	assert.Equal(t, model.PromotionStarReviewResultSkip, result.Items[2].Result, "refund bounds known at preview are skipped")
	assert.Equal(t, model.PromotionStarReviewResultSkip, result.Items[3].Result, "original review dependencies known at preview are skipped")
	assert.Equal(t, model.PromotionStarReviewResultFail, result.Items[4].Result, "capacity changed after preview must preserve the partial-failure contract")
	stored, err := model.GetPromotionStarEventByID(original.ID)
	require.NoError(t, err)
	assert.Equal(t, "100", stored.Quota)
	assert.Equal(t, "30", stored.RefundedQuota)
	assert.Equal(t, "3", stored.ReversedCommissionQuota)
	for _, refund := range refunds[1:] {
		stored, err := model.GetPromotionStarEventByID(refund.ID)
		require.NoError(t, err)
		assert.Equal(t, model.PromotionStarEventReview, stored.State, "skipped or failed items must not retain any transition")
		assert.NotContains(t, stored.InternalEvidence, "Administrator")
	}
	stored, err = model.GetPromotionStarEventByID(concurrentOriginal.ID)
	require.NoError(t, err)
	assert.Equal(t, "30", stored.RefundedQuota, "a live-capacity rejection must not reserve any additional refund")
	assert.Equal(t, "3", stored.ReversedCommissionQuota)
	require.NoError(t, model.ProcessPromotionStarEvents(100))
	var entries []model.PromotionStarLedgerEntry
	require.NoError(t, model.DB.Where("user_id = ?", promoter.Id).Find(&entries).Error)
	require.Len(t, entries, 4)
	totals, err := model.GetPromotionStarSummary(promoter.Id, model.PromotionStarQuery{})
	require.NoError(t, err)
	assert.Equal(t, "14", totals.NetCommissionQuota)
	var storedPromoter model.User
	require.NoError(t, model.DB.First(&storedPromoter, promoter.Id).Error)
	assert.Zero(t, storedPromoter.Quota, "review must never move wallet funds")
	freshProof = promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarReviewBatch, operationContext)
	response = promotionStarAPIRequest(engine, http.MethodPost, batchPath+"/execute", token, freshProof, body)
	assert.Contains(t, response.Body.String(), `"success":false`)
	require.NoError(t, model.ProcessPromotionStarEvents(100))
	require.NoError(t, model.DB.Where("user_id = ?", promoter.Id).Find(&entries).Error)
	assert.Len(t, entries, 4, "resuming materialized results does not duplicate commissions")
	var audits []model.AuditLog
	require.NoError(t, model.LOG_DB.Where("user_id = ? AND action = ?", admin.Id, "promotion_star.review_batch.execute").Find(&audits).Error)
	require.NotEmpty(t, audits)
	assert.False(t, audits[len(audits)-1].Success)
	encoded, err := common.Marshal(audits)
	require.NoError(t, err)
	for _, secret := range []string{proof, freshProof, identity.SessionID, "promotion-star-test-password", "Verify refunds against frozen original"} {
		assert.NotContains(t, string(encoded), secret)
	}
}

func TestPromotionStarReviewBatchRejectsInvalidSelectionAndExpiredPreview(t *testing.T) {
	engine := setupPromotionStarAPI(t)
	admin, identity, token := promotionStarAPIUser(t, common.RoleAdminUser, 0)
	promoter, _, _ := promotionStarAPIUser(t, common.RoleCommonUser, 0)
	invitee, _, _ := promotionStarAPIUser(t, common.RoleCommonUser, promoter.Id)
	at := time.Now().Add(-time.Minute).UnixMilli()
	_, err := model.SetPromotionStarProfile(model.PromotionStarProfileInput{UserID: promoter.Id, Status: model.PromotionStarStatusActive,
		RateBPS: 1000, EffectiveAtMS: at - 1, OperatorID: admin.Id, Reason: "Review profile"})
	require.NoError(t, err)
	event, err := model.RecordPromotionStarEvent(nil, model.PromotionStarEventInput{EventKey: fmt.Sprintf("batch-invalid-%d", promoter.Id), UserID: invitee.Id,
		Kind: model.PromotionStarKindConsumption, Source: model.PromotionStarSourceWalletUsage, Quota: "100", State: model.PromotionStarEventReview, SettledAtMS: at})
	require.NoError(t, err)
	previewPath := "/api/promotion-star/admin/review-batches/preview"
	for _, body := range []string{
		`{"selection":"ids","event_ids":[],"action":"confirm","reason":"Review"}`,
		fmt.Sprintf(`{"selection":"ids","event_ids":[%d,%d],"action":"confirm","reason":"Review"}`, event.ID, event.ID),
		fmt.Sprintf(`{"selection":"ids","event_ids":[%d,0],"action":"confirm","reason":"Review"}`, event.ID),
		`{"selection":"ids","event_ids":[-1],"action":"confirm","reason":"Review"}`,
		`{"selection":"filter","event_ids":[],"action":"confirm","reason":"Review"}`,
		`{"selection":"filter","filters":{"p":1},"action":"confirm","reason":"Review"}`,
		`{"selection":"filter","filters":{"state":"processed"},"action":"confirm","reason":"Review"}`,
		`{"selection":"filter","action":"pending","reason":"Review"}`,
		`{"selection":"filter","action":"confirm","reason":" "}`,
		`{"selection":"filter","action":"confirm","reason":"Review","operator_id":1}`,
		`{"selection":"filter","action":"confirm","reason":"Review"} {}`,
		`{"selection":"filter","filters":null,"action":"confirm","reason":"Review"}`,
	} {
		assert.Equal(t, http.StatusBadRequest, promotionStarAPIRequest(engine, http.MethodPost, previewPath, token, "", body).Code, body)
	}
	ids := make([]int64, model.PromotionStarReviewBatchLimit+1)
	for i := range ids {
		ids[i] = int64(i + 1)
	}
	oversized, err := common.Marshal(map[string]any{"selection": "ids", "event_ids": ids, "action": "confirm", "reason": "Review"})
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, promotionStarAPIRequest(engine, http.MethodPost, previewPath, token, "", string(oversized)).Code, "over-cap selected IDs are rejected before truncation")
	body := fmt.Sprintf(`{"selection":"ids","event_ids":[%d],"action":"exclude","reason":"Exclude unresolved intent"}`, event.ID)
	preview := promotionStarAPIBatchPage(t, promotionStarAPIRequest(engine, http.MethodPost, previewPath, token, "", body))
	context := service.PromotionStarReviewBatchContext{BatchID: preview.Batch.ID, SnapshotHash: preview.Batch.SnapshotHash, Action: "exclude", Reason: preview.Batch.Reason}
	proof := promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarReviewBatch, context)
	executeBody := fmt.Sprintf(`{"snapshot_hash":"%s","action":"exclude","reason":"Exclude unresolved intent"}`, preview.Batch.SnapshotHash)
	batchPath := fmt.Sprintf("/api/promotion-star/admin/review-batches/%d/execute", preview.Batch.ID)
	require.NoError(t, model.DB.Model(&model.PromotionStarReviewBatch{}).Where("id = ?", preview.Batch.ID).Update("expires_at_ms", time.Now().Add(-time.Minute).UnixMilli()).Error)
	response := promotionStarAPIRequest(engine, http.MethodPost, batchPath, token, proof, executeBody)
	assert.Equal(t, http.StatusConflict, response.Code)
	assert.Contains(t, response.Body.String(), "PROMOTION_STAR_BATCH_EXPIRED")
	stored, err := model.GetPromotionStarEventByID(event.ID)
	require.NoError(t, err)
	assert.Equal(t, model.PromotionStarEventReview, stored.State, "never-authorized expired preview needs a new snapshot")
	preview = promotionStarAPIBatchPage(t, promotionStarAPIRequest(engine, http.MethodPost, previewPath, token, "", body))
	context.BatchID, context.SnapshotHash = preview.Batch.ID, preview.Batch.SnapshotHash
	proof = promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarReviewBatch, context)
	require.NoError(t, model.DB.Model(&model.AuthFlow{}).Where("user_id = ? AND consumed_at IS NULL", admin.Id).Update("expires_at", time.Now().Add(-time.Minute)).Error)
	executeBody = fmt.Sprintf(`{"snapshot_hash":"%s","action":"exclude","reason":"Exclude unresolved intent"}`, preview.Batch.SnapshotHash)
	batchPath = fmt.Sprintf("/api/promotion-star/admin/review-batches/%d/execute", preview.Batch.ID)
	response = promotionStarAPIRequest(engine, http.MethodPost, batchPath, token, proof, executeBody)
	assert.Contains(t, response.Body.String(), "SECURITY_PROOF_EXPIRED")
	proof = promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarReviewBatch, context)
	result := promotionStarAPIBatchPage(t, promotionStarAPIRequest(engine, http.MethodPost, batchPath, token, proof, executeBody))
	assert.Equal(t, 1, result.Batch.SuccessCount)
	assert.Equal(t, model.PromotionStarEventIgnored, result.Items[0].ResultState)
}

func TestPromotionStarAutoReviewPolicyAPIProofsAndVersioning(t *testing.T) {
	engine := setupPromotionStarAPI(t)
	admin, identity, token := promotionStarAPIUser(t, common.RoleAdminUser, 0)
	promoter, _, promoterToken := promotionStarAPIUser(t, common.RoleCommonUser, 0)
	other, _, _ := promotionStarAPIUser(t, common.RoleCommonUser, 0)
	at := time.Now().Add(-time.Minute).UnixMilli()
	_, err := model.SetPromotionStarProfile(model.PromotionStarProfileInput{UserID: promoter.Id, Status: model.PromotionStarStatusActive,
		RateBPS: 1000, EffectiveAtMS: at - 1, OperatorID: admin.Id, Reason: "Review profile"})
	require.NoError(t, err)
	path := fmt.Sprintf("/api/promotion-star/admin/profiles/%d/auto-review", promoter.Id)
	response := promotionStarAPIRequest(engine, http.MethodGet, path, token, "", "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var envelope struct {
		Data model.PromotionStarAutoPolicy `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &envelope))
	assert.False(t, envelope.Data.Enabled)
	assert.Zero(t, envelope.Data.Version)
	assert.Equal(t, http.StatusForbidden, promotionStarAPIRequest(engine, http.MethodGet, path, promoterToken, "", "").Code)
	context := service.PromotionStarAutoReviewContext{UserID: promoter.Id, Enabled: true, ExpectedVersion: 0, Reason: "Enable committed-receipt review"}
	proof := promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarAutoReview, context)
	body := `{"enabled":true,"expected_version":0,"reason":"Enable committed-receipt review"}`
	assert.Contains(t, promotionStarAPIRequest(engine, http.MethodPatch, path, token, "", body).Body.String(), "SECURITY_PROOF_REQUIRED")
	for _, attempt := range []struct{ path, body string }{
		{fmt.Sprintf("/api/promotion-star/admin/profiles/%d/auto-review", other.Id), body},
		{path, strings.Replace(body, "true", "false", 1)},
		{path, strings.Replace(body, `"expected_version":0`, `"expected_version":1`, 1)},
		{path, strings.Replace(body, "Enable committed-receipt review", "Other reason", 1)},
	} {
		response := promotionStarAPIRequest(engine, http.MethodPatch, attempt.path, token, proof, attempt.body)
		assert.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
		assert.Contains(t, response.Body.String(), "SECURITY_PROOF_CONTEXT_MISMATCH")
	}
	for _, invalid := range []string{
		`{"enabled":null,"expected_version":0,"reason":"Enable committed-receipt review"}`,
		`{"enabled":1,"expected_version":0,"reason":"Enable committed-receipt review"}`,
		`{"enabled":true,"reason":"Enable committed-receipt review"}`,
		`{"enabled":true,"expected_version":-1,"reason":"Enable committed-receipt review"}`,
		`{"enabled":true,"expected_version":0,"reason":"Enable committed-receipt review","user_id":1}`,
		`{"enabled":true,"expected_version":0,"reason":"Enable committed-receipt review","effective_at_ms":1}`,
	} {
		assert.Equal(t, http.StatusBadRequest, promotionStarAPIRequest(engine, http.MethodPatch, path, token, proof, invalid).Code, invalid)
	}
	response = promotionStarAPIRequest(engine, http.MethodPatch, path, token, proof, body)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &envelope))
	assert.True(t, envelope.Data.Enabled)
	assert.EqualValues(t, 1, envelope.Data.Version)
	assert.Equal(t, admin.Id, envelope.Data.OperatorID)
	assert.Positive(t, envelope.Data.EffectiveAtMS)
	assert.Contains(t, promotionStarAPIRequest(engine, http.MethodPatch, path, token, proof, body).Body.String(), "SECURITY_PROOF_CONSUMED")
	staleProof := promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarAutoReview, context)
	assert.Equal(t, http.StatusConflict, promotionStarAPIRequest(engine, http.MethodPatch, path, token, staleProof, body).Code)
	context.Enabled, context.ExpectedVersion, context.Reason = false, 1, "Disable future automatic review"
	proof = promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarAutoReview, context)
	body = `{"enabled":false,"expected_version":1,"reason":"Disable future automatic review"}`
	response = promotionStarAPIRequest(engine, http.MethodPatch, path, token, proof, body)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &envelope))
	assert.False(t, envelope.Data.Enabled)
	assert.EqualValues(t, 2, envelope.Data.Version)
	var changes []model.PromotionStarAutoPolicyChange
	require.NoError(t, model.DB.Where("user_id = ?", promoter.Id).Order("version ASC").Find(&changes).Error)
	require.Len(t, changes, 2)
	assert.True(t, changes[0].Enabled)
	assert.False(t, changes[1].Enabled)
	policy, err := model.GetPromotionStarAutoPolicy(promoter.Id)
	require.NoError(t, err)
	assert.Equal(t, envelope.Data, *policy)
}

func TestPromotionStarReviewBatchCapsFilteredSnapshotWithoutTruncation(t *testing.T) {
	engine := setupPromotionStarAPI(t)
	admin, _, token := promotionStarAPIUser(t, common.RoleAdminUser, 0)
	promoter, _, _ := promotionStarAPIUser(t, common.RoleCommonUser, 0)
	invitee, _, _ := promotionStarAPIUser(t, common.RoleCommonUser, promoter.Id)
	at := time.Now().Add(-time.Minute).UnixMilli()
	// Exactly the documented cap and one extra record exercise the real query
	// boundary, not a stress loop. No wallet or commission worker is involved.
	events := make([]model.PromotionStarEvent, model.PromotionStarReviewBatchLimit+1)
	ids := make([]int64, 0, model.PromotionStarReviewBatchLimit)
	for i := range events {
		key := fmt.Sprintf("batch-cap-%d-%d", promoter.Id, i)
		events[i] = model.PromotionStarEvent{
			EventKey: key, KeyHash: fmt.Sprintf("%x", common.Sha256Raw([]byte(key))), Kind: model.PromotionStarKindConsumption,
			Source: model.PromotionStarSourceWalletUsage, UserID: invitee.Id, PromoterUserID: promoter.Id,
			State: model.PromotionStarEventReview, FinalizedState: model.PromotionStarEventReview, Quota: "1", ReservationQuota: "0",
			CommissionQuota: "0", RefundedQuota: "0", ReversedCommissionQuota: "0", SettledAtMS: at,
			CreatedAtMS: at, UpdatedAtMS: at,
		}
	}
	require.NoError(t, model.DB.CreateInBatches(&events, 20).Error)
	body := fmt.Sprintf(`{"selection":"filter","filters":{"user_id":%d},"action":"confirm","reason":"Review all historical records"}`, promoter.Id)
	response := promotionStarAPIRequest(engine, http.MethodPost, "/api/promotion-star/admin/review-batches/preview", token, "", body)
	assert.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
	var batches int64
	require.NoError(t, model.DB.Model(&model.PromotionStarReviewBatch{}).Where("owner_id = ?", admin.Id).Count(&batches).Error)
	assert.Zero(t, batches, "over-cap filters must not silently save a truncated authorization")
	for _, event := range events[:model.PromotionStarReviewBatchLimit] {
		ids = append(ids, event.ID)
	}
	payload, err := common.Marshal(map[string]any{"selection": "ids", "event_ids": ids, "filters": map[string]any{"user_id": promoter.Id}, "action": "confirm", "reason": "Review exactly the allowed cap"})
	require.NoError(t, err)
	preview := promotionStarAPIBatchPage(t, promotionStarAPIRequest(engine, http.MethodPost, "/api/promotion-star/admin/review-batches/preview", token, "", string(payload)))
	assert.Equal(t, model.PromotionStarReviewBatchLimit, preview.Batch.Total)
	assert.Equal(t, "1000", preview.Batch.ConsumptionQuota)
	assert.Len(t, preview.Items, 20)
	lastPage := promotionStarAPIBatchPage(t, promotionStarAPIRequest(engine, http.MethodGet, fmt.Sprintf("/api/promotion-star/admin/review-batches/%d?p=10&page_size=100", preview.Batch.ID), token, "", ""))
	require.Len(t, lastPage.Items, 100)
	assert.Equal(t, events[999].ID, lastPage.Items[99].EventID)
	assert.Equal(t, 1000, lastPage.Batch.RemainingCount)
}

func TestPromotionStarReviewBatchCheckpointsRollbackAndResume(t *testing.T) {
	engine := setupPromotionStarAPI(t)
	admin, identity, token := promotionStarAPIUser(t, common.RoleAdminUser, 0)
	promoter, _, _ := promotionStarAPIUser(t, common.RoleCommonUser, 0)
	invitee, _, _ := promotionStarAPIUser(t, common.RoleCommonUser, promoter.Id)
	at := time.Now().Add(-time.Minute).UnixMilli()
	_, err := model.SetPromotionStarProfile(model.PromotionStarProfileInput{UserID: promoter.Id, Status: model.PromotionStarStatusActive,
		RateBPS: 1000, EffectiveAtMS: at - 1, OperatorID: admin.Id, Reason: "Review profile"})
	require.NoError(t, err)
	var events []*model.PromotionStarEvent
	for i := range 2 {
		event, err := model.RecordPromotionStarEvent(nil, model.PromotionStarEventInput{EventKey: fmt.Sprintf("batch-checkpoint-%d-%d", promoter.Id, i), UserID: invitee.Id,
			Kind: model.PromotionStarKindConsumption, Source: model.PromotionStarSourceWalletUsage, Quota: "100", State: model.PromotionStarEventReview, SettledAtMS: at})
		require.NoError(t, err)
		events = append(events, event)
	}
	previewBody := fmt.Sprintf(`{"selection":"filter","filters":{"user_id":%d},"action":"confirm","reason":"Commit exact checkpoint"}`, promoter.Id)
	preview := promotionStarAPIBatchPage(t, promotionStarAPIRequest(engine, http.MethodPost, "/api/promotion-star/admin/review-batches/preview", token, "", previewBody))
	injected := errors.New("PRIVATE checkpoint database failure")
	const callbackName = "promotion_star_test:fail_checkpoint"
	require.NoError(t, model.DB.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
		item, ok := tx.Statement.Model.(*model.PromotionStarReviewBatchItem)
		if ok && item.EventID == events[1].ID {
			tx.AddError(injected)
		}
	}))
	t.Cleanup(func() { _ = model.DB.Callback().Update().Remove(callbackName) })
	context := service.PromotionStarReviewBatchContext{BatchID: preview.Batch.ID, SnapshotHash: preview.Batch.SnapshotHash, Action: "confirm", Reason: preview.Batch.Reason}
	proof := promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarReviewBatch, context)
	path := fmt.Sprintf("/api/promotion-star/admin/review-batches/%d/execute", preview.Batch.ID)
	body := fmt.Sprintf(`{"snapshot_hash":"%s","action":"confirm","reason":"Commit exact checkpoint"}`, preview.Batch.SnapshotHash)
	response := promotionStarAPIRequest(engine, http.MethodPost, path, token, proof, body)
	result := promotionStarAPIBatchPage(t, response)
	assert.Contains(t, response.Body.String(), `"success":false`)
	assert.Contains(t, response.Body.String(), "PROMOTION_STAR_BATCH_PAUSED")
	assert.NotContains(t, response.Body.String(), "PRIVATE")
	assert.Equal(t, 1, result.Batch.ProcessedCount)
	assert.Equal(t, 1, result.Batch.SuccessCount)
	assert.Equal(t, 1, result.Batch.RemainingCount)
	assert.Equal(t, model.PromotionStarReviewBatchPaused, result.Batch.Status)
	stored, err := model.GetPromotionStarEventByID(events[1].ID)
	require.NoError(t, err)
	assert.Equal(t, model.PromotionStarEventReview, stored.State, "failed checkpoint must roll back its event transition too")
	assert.NotContains(t, stored.InternalEvidence, "Administrator")
	require.NoError(t, model.DB.Callback().Update().Remove(callbackName))
	// Force an apparent domain rejection after the real event write, then fail
	// the savepoint rollback itself. The only safe result is outer rollback.
	const domainCallback = "promotion_star_test:domain_after_write"
	const rollbackCallback = "promotion_star_test:rollback_failure"
	rollbackAttempted := false
	require.NoError(t, model.DB.Callback().Update().After("gorm:update").Register(domainCallback, func(tx *gorm.DB) {
		if tx.Statement.Table == "promotion_star_events" && tx.Error == nil {
			if values, ok := tx.Statement.Dest.(map[string]any); ok && values["state"] == model.PromotionStarEventPending {
				tx.AddError(model.ErrPromotionStarInvalid)
			}
		}
	}))
	require.NoError(t, model.DB.Callback().Raw().Before("gorm:raw").Register(rollbackCallback, func(tx *gorm.DB) {
		if strings.HasPrefix(tx.Statement.SQL.String(), "ROLLBACK TO SAVEPOINT ps_review_") {
			rollbackAttempted = true
			tx.AddError(errors.New("PRIVATE rollback failure"))
		}
	}))
	t.Cleanup(func() {
		_ = model.DB.Callback().Update().Remove(domainCallback)
		_ = model.DB.Callback().Raw().Remove(rollbackCallback)
	})
	proof = promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarReviewBatch, context)
	response = promotionStarAPIRequest(engine, http.MethodPost, path, token, proof, body)
	result = promotionStarAPIBatchPage(t, response)
	assert.True(t, rollbackAttempted)
	assert.Contains(t, response.Body.String(), "PROMOTION_STAR_BATCH_PAUSED")
	assert.NotContains(t, response.Body.String(), "PRIVATE")
	assert.Equal(t, 1, result.Batch.ProcessedCount)
	assert.Zero(t, result.Batch.FailCount, "a failed rollback cannot materialize a domain failure checkpoint")
	assert.Equal(t, 1, result.Batch.RemainingCount)
	stored, err = model.GetPromotionStarEventByID(events[1].ID)
	require.NoError(t, err)
	assert.Equal(t, model.PromotionStarEventReview, stored.State)
	assert.NotContains(t, stored.InternalEvidence, "Administrator")
	require.NoError(t, model.DB.Callback().Update().Remove(domainCallback))
	require.NoError(t, model.DB.Callback().Raw().Remove(rollbackCallback))
	proof = promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarReviewBatch, context)
	response = promotionStarAPIRequest(engine, http.MethodPost, path, token, proof, body)
	result = promotionStarAPIBatchPage(t, response)
	assert.Contains(t, response.Body.String(), `"success":true`)
	assert.Equal(t, 2, result.Batch.ProcessedCount)
	assert.Equal(t, 2, result.Batch.SuccessCount)
	assert.Zero(t, result.Batch.RemainingCount)
	require.NoError(t, model.ProcessPromotionStarEvents(100))
	var entries int64
	require.NoError(t, model.DB.Model(&model.PromotionStarLedgerEntry{}).Where("user_id = ?", promoter.Id).Count(&entries).Error)
	assert.EqualValues(t, 2, entries, "resume cannot repeat a committed item")
}

func TestPromotionStarReviewBatchRechecksCurrentAuthorityForEveryItem(t *testing.T) {
	for _, change := range []string{"session_revoked", "role_demoted"} {
		t.Run(change, func(t *testing.T) {
			engine := setupPromotionStarAPI(t)
			admin, identity, token := promotionStarAPIUser(t, common.RoleAdminUser, 0)
			promoter, _, _ := promotionStarAPIUser(t, common.RoleCommonUser, 0)
			invitee, _, _ := promotionStarAPIUser(t, common.RoleCommonUser, promoter.Id)
			at := time.Now().Add(-time.Minute).UnixMilli()
			_, err := model.SetPromotionStarProfile(model.PromotionStarProfileInput{UserID: promoter.Id, Status: model.PromotionStarStatusActive,
				RateBPS: 1000, EffectiveAtMS: at - 1, OperatorID: admin.Id, Reason: "Review profile"})
			require.NoError(t, err)
			var events []*model.PromotionStarEvent
			for i := range 2 {
				event, err := model.RecordPromotionStarEvent(nil, model.PromotionStarEventInput{EventKey: fmt.Sprintf("batch-revoke-%d-%d", promoter.Id, i), UserID: invitee.Id,
					Kind: model.PromotionStarKindConsumption, Source: model.PromotionStarSourceWalletUsage, Quota: "100", State: model.PromotionStarEventReview, SettledAtMS: at})
				require.NoError(t, err)
				events = append(events, event)
			}
			previewBody := fmt.Sprintf(`{"selection":"filter","filters":{"user_id":%d},"action":"confirm","reason":"Verify while authority is current"}`, promoter.Id)
			preview := promotionStarAPIBatchPage(t, promotionStarAPIRequest(engine, http.MethodPost, "/api/promotion-star/admin/review-batches/preview", token, "", previewBody))
			const callbackName = "promotion_star_test:revoke_after_checkpoint"
			require.NoError(t, model.DB.Callback().Update().After("gorm:update").Register(callbackName, func(tx *gorm.DB) {
				item, ok := tx.Statement.Model.(*model.PromotionStarReviewBatchItem)
				if !ok || item.EventID != events[0].ID || tx.Error != nil {
					return
				}
				db := tx.Session(&gorm.Session{NewDB: true})
				if change == "session_revoked" {
					tx.AddError(db.Model(&model.UserSession{}).Where("sid = ?", identity.SessionID).Update("revoked_at", time.Now().Unix()).Error)
				} else {
					tx.AddError(db.Model(&model.User{}).Where("id = ?", admin.Id).Update("role", common.RoleCommonUser).Error)
				}
			}))
			t.Cleanup(func() { _ = model.DB.Callback().Update().Remove(callbackName) })
			context := service.PromotionStarReviewBatchContext{BatchID: preview.Batch.ID, SnapshotHash: preview.Batch.SnapshotHash, Action: "confirm", Reason: preview.Batch.Reason}
			proof := promotionStarAPIProof(t, identity, service.VerificationScopePromotionStarReviewBatch, context)
			body := fmt.Sprintf(`{"snapshot_hash":"%s","action":"confirm","reason":"Verify while authority is current"}`, preview.Batch.SnapshotHash)
			response := promotionStarAPIRequest(engine, http.MethodPost, fmt.Sprintf("/api/promotion-star/admin/review-batches/%d/execute", preview.Batch.ID), token, proof, body)
			assert.Contains(t, response.Body.String(), `"success":false`)
			assert.NotContains(t, response.Body.String(), preview.Batch.SnapshotHash, "revoked sessions cannot read batch details")
			denied := promotionStarAPIRequest(engine, http.MethodGet, fmt.Sprintf("/api/promotion-star/admin/review-batches/%d", preview.Batch.ID), token, "", "")
			assert.Contains(t, []int{http.StatusUnauthorized, http.StatusForbidden}, denied.Code)
			assert.NotContains(t, denied.Body.String(), "PROMOTION_STAR_BATCH_ACCESS_DENIED", "current role and session failures must remain fail-closed, not object access denials")
			var envelope map[string]any
			require.NoError(t, common.Unmarshal(denied.Body.Bytes(), &envelope))
			assert.NotContains(t, envelope, "data")
			var batch model.PromotionStarReviewBatch
			require.NoError(t, model.DB.First(&batch, preview.Batch.ID).Error)
			assert.Equal(t, 1, batch.ProcessedCount)
			assert.Equal(t, 1, batch.SuccessCount)
			assert.Equal(t, 1, batch.RemainingCount)
			assert.Equal(t, model.PromotionStarReviewBatchPaused, batch.Status)
			for i, event := range events {
				stored, err := model.GetPromotionStarEventByID(event.ID)
				require.NoError(t, err)
				if i == 0 {
					assert.Equal(t, model.PromotionStarEventPending, stored.State)
				} else {
					assert.Equal(t, model.PromotionStarEventReview, stored.State, "subsequent items cannot inherit revoked authority")
				}
			}
		})
	}
}

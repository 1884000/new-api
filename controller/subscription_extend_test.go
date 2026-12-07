package controller

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newSubscriptionExtendTestRouter mirrors the production path, so the access
// token route rules keyed by gin full path apply unchanged.
func newSubscriptionExtendTestRouter() *gin.Engine {
	router := gin.New()
	router.Use(middleware.RequestId(), middleware.AccessTokenAudit())
	subscriptionAdminRoute := router.Group("/api/subscription/admin", middleware.AdminAuth())
	subscriptionAdminRoute.POST("/user_subscriptions/:id/extend", AdminExtendUserSubscription)
	return router
}

type subscriptionExtendResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Code    string `json:"code"`
	Data    struct {
		Applied       bool  `json:"applied"`
		EndTimeBefore int64 `json:"end_time_before"`
		EndTimeAfter  int64 `json:"end_time_after"`
		QuotaAdded    int64 `json:"quota_added"`
		Subscription  struct {
			Id          int    `json:"id"`
			UserId      int    `json:"user_id"`
			PlanId      int    `json:"plan_id"`
			AmountTotal int64  `json:"amount_total"`
			AmountUsed  int64  `json:"amount_used"`
			StartTime   int64  `json:"start_time"`
			EndTime     int64  `json:"end_time"`
			Status      string `json:"status"`
		} `json:"subscription"`
	} `json:"data"`
}

func parseSubscriptionExtendResponse(t *testing.T, recorder *httptest.ResponseRecorder) subscriptionExtendResponse {
	t.Helper()
	var response subscriptionExtendResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	return response
}

func subscriptionExtendRequest(router http.Handler, idPart string, token string, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/api/subscription/admin/user_subscriptions/"+idPart+"/extend", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func countSubscriptionExtendAuditRows(t *testing.T) int64 {
	t.Helper()
	var rows int64
	require.NoError(t, model.LOG_DB.Model(&model.AuditLog{}).
		Where("action = ? OR content LIKE ?", "subscription.user_subscription_extend", "Extended subscription%").
		Count(&rows).Error)
	return rows
}

func TestSubscriptionExtendAdminEndpoint(t *testing.T) {
	admin, _ := setupAccessTokenAudit(t)
	confirmPaymentComplianceForTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.SubscriptionPlan{}, &model.UserSubscription{}))

	owner := &model.User{Username: "extend-owner", Password: "placeholder", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default"}
	require.NoError(t, model.DB.Create(owner).Error)
	plan := &model.SubscriptionPlan{Title: "Extend Pro", PriceAmount: 10, DurationUnit: model.SubscriptionDurationMonth, DurationValue: 1, TotalAmount: 1000}
	require.NoError(t, model.DB.Create(plan).Error)
	require.NoError(t, model.PurgeSubscriptionPlanCache())

	pat, _ := createScopedAccessToken(t, admin.Id, 0, "billing:read", "billing:write")
	router := newSubscriptionExtendTestRouter()

	seedActiveSubscription := func(t *testing.T) *model.UserSubscription {
		t.Helper()
		sub := &model.UserSubscription{
			UserId:      owner.Id,
			PlanId:      plan.Id,
			AmountTotal: plan.TotalAmount,
			StartTime:   time.Now().Unix(),
			EndTime:     time.Now().Add(72 * time.Hour).Unix(),
			Status:      "active",
		}
		require.NoError(t, model.DB.Create(sub).Error)
		return sub
	}

	var appliedSubId int
	var appliedEndTimeBefore int64
	var appliedEndTimeAfter int64

	t.Run("extends once with a matching expected end time", func(t *testing.T) {
		sub := seedActiveSubscription(t)
		body, err := common.Marshal(map[string]any{"expected_end_time": sub.EndTime})
		require.NoError(t, err)
		recorder := subscriptionExtendRequest(router, strconv.Itoa(sub.Id), pat, string(body))
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		resp := parseSubscriptionExtendResponse(t, recorder)
		assert.True(t, resp.Success)
		assert.True(t, resp.Data.Applied)
		assert.Equal(t, sub.EndTime, resp.Data.EndTimeBefore)
		assert.Greater(t, resp.Data.EndTimeAfter, resp.Data.EndTimeBefore)
		assert.EqualValues(t, plan.TotalAmount, resp.Data.QuotaAdded)
		assert.Equal(t, resp.Data.EndTimeAfter, resp.Data.Subscription.EndTime)
		assert.Equal(t, sub.Id, resp.Data.Subscription.Id)
		assert.Equal(t, owner.Id, resp.Data.Subscription.UserId)
		assert.EqualValues(t, 0, resp.Data.Subscription.AmountUsed)
		assert.Equal(t, "active", resp.Data.Subscription.Status)
		appliedSubId = sub.Id
		appliedEndTimeBefore = sub.EndTime
		appliedEndTimeAfter = resp.Data.EndTimeAfter
	})

	t.Run("second request with the same expected value does not extend", func(t *testing.T) {
		body, err := common.Marshal(map[string]any{"expected_end_time": appliedEndTimeBefore})
		require.NoError(t, err)
		recorder := subscriptionExtendRequest(router, strconv.Itoa(appliedSubId), pat, string(body))
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		resp := parseSubscriptionExtendResponse(t, recorder)
		assert.True(t, resp.Success)
		assert.False(t, resp.Data.Applied)
		assert.Equal(t, appliedEndTimeAfter, resp.Data.EndTimeBefore)
		assert.Equal(t, appliedEndTimeAfter, resp.Data.EndTimeAfter)
	})

	t.Run("an applied extend writes two audit rows and a skipped one none", func(t *testing.T) {
		assert.EqualValues(t, 2, countSubscriptionExtendAuditRows(t))
	})

	t.Run("no body and an empty object extend unconditionally", func(t *testing.T) {
		for _, body := range []string{"", "{}"} {
			sub := seedActiveSubscription(t)
			recorder := subscriptionExtendRequest(router, strconv.Itoa(sub.Id), pat, body)
			require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
			resp := parseSubscriptionExtendResponse(t, recorder)
			assert.True(t, resp.Success, body)
			assert.True(t, resp.Data.Applied, body)
		}
	})

	t.Run("read only token is denied", func(t *testing.T) {
		token, _ := createScopedAccessToken(t, admin.Id, 0, "billing:read")
		sub := seedActiveSubscription(t)
		recorder := subscriptionExtendRequest(router, strconv.Itoa(sub.Id), token, "{}")
		assert.Equal(t, http.StatusForbidden, recorder.Code, recorder.Body.String())
		resp := parseSubscriptionExtendResponse(t, recorder)
		assert.Equal(t, "ACCESS_TOKEN_SCOPE_DENIED", resp.Code)
	})

	t.Run("missing authorization is unauthorized", func(t *testing.T) {
		sub := seedActiveSubscription(t)
		request := httptest.NewRequest(http.MethodPost, "/api/subscription/admin/user_subscriptions/"+strconv.Itoa(sub.Id)+"/extend", strings.NewReader("{}"))
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		assert.Equal(t, http.StatusUnauthorized, recorder.Code)
	})

	t.Run("malformed requests are rejected", func(t *testing.T) {
		sub := seedActiveSubscription(t)
		for _, tc := range []struct {
			name   string
			idPart string
			body   string
		}{
			{name: "non numeric id", idPart: "abc", body: "{}"},
			{name: "zero expected time", idPart: strconv.Itoa(sub.Id), body: `{"expected_end_time":0}`},
			{name: "negative expected time", idPart: strconv.Itoa(sub.Id), body: `{"expected_end_time":-1}`},
			{name: "invalid json", idPart: strconv.Itoa(sub.Id), body: "not json"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				recorder := subscriptionExtendRequest(router, tc.idPart, pat, tc.body)
				require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
				resp := parseSubscriptionExtendResponse(t, recorder)
				assert.Equal(t, "INVALID_REQUEST", resp.Code)
			})
		}
	})

	t.Run("missing subscription is not found", func(t *testing.T) {
		recorder := subscriptionExtendRequest(router, "99999999", pat, "{}")
		require.Equal(t, http.StatusNotFound, recorder.Code, recorder.Body.String())
		resp := parseSubscriptionExtendResponse(t, recorder)
		assert.Equal(t, "SUBSCRIPTION_NOT_FOUND", resp.Code)
	})

	t.Run("expired and cancelled subscriptions are rejected", func(t *testing.T) {
		sub := seedActiveSubscription(t)
		require.NoError(t, model.DB.Model(&model.UserSubscription{}).Where("id = ?", sub.Id).Update("status", "expired").Error)
		recorder := subscriptionExtendRequest(router, strconv.Itoa(sub.Id), pat, "{}")
		require.Equal(t, http.StatusConflict, recorder.Code, recorder.Body.String())
		resp := parseSubscriptionExtendResponse(t, recorder)
		assert.Equal(t, "SUBSCRIPTION_EXPIRED", resp.Code)

		require.NoError(t, model.DB.Model(&model.UserSubscription{}).Where("id = ?", sub.Id).Update("status", "cancelled").Error)
		recorder = subscriptionExtendRequest(router, strconv.Itoa(sub.Id), pat, "{}")
		require.Equal(t, http.StatusConflict, recorder.Code, recorder.Body.String())
		resp = parseSubscriptionExtendResponse(t, recorder)
		assert.Equal(t, "SUBSCRIPTION_CANCELLED", resp.Code)
	})

	t.Run("plan without a valid duration is unprocessable", func(t *testing.T) {
		sub := seedActiveSubscription(t)
		require.NoError(t, model.DB.Model(&model.SubscriptionPlan{}).Where("id = ?", plan.Id).
			Updates(map[string]any{"duration_unit": model.SubscriptionDurationCustom, "custom_seconds": 0}).Error)
		require.NoError(t, model.PurgeSubscriptionPlanCache())
		recorder := subscriptionExtendRequest(router, strconv.Itoa(sub.Id), pat, "{}")
		require.Equal(t, http.StatusUnprocessableEntity, recorder.Code, recorder.Body.String())
		resp := parseSubscriptionExtendResponse(t, recorder)
		assert.Equal(t, "PLAN_DURATION_INVALID", resp.Code)
	})
}

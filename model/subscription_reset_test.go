package model

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedSubscriptionResetPlan(t *testing.T, plan *SubscriptionPlan) {
	t.Helper()
	require.NoError(t, DB.Create(plan).Error)
}

func seedSubscriptionResetSub(t *testing.T, sub *UserSubscription) {
	t.Helper()
	require.NoError(t, DB.Create(sub).Error)
}

func getSubscriptionResetSub(t *testing.T, id int) UserSubscription {
	t.Helper()
	var sub UserSubscription
	require.NoError(t, DB.Where("id = ?", id).First(&sub).Error)
	return sub
}

func TestAdminResetUserSubscriptionsByPlanResetsAllActiveMatchesAndAdvancesTime(t *testing.T) {
	truncateTables(t)

	now := GetDBTimestamp()
	plan := &SubscriptionPlan{
		Id:               9101,
		Title:            "Pro",
		PriceAmount:      10,
		DurationUnit:     SubscriptionDurationMonth,
		DurationValue:    1,
		TotalAmount:      1000,
		QuotaResetPeriod: SubscriptionResetDaily,
	}
	otherPlan := &SubscriptionPlan{
		Id:               9102,
		Title:            "Basic",
		PriceAmount:      1,
		DurationUnit:     SubscriptionDurationMonth,
		DurationValue:    1,
		TotalAmount:      100,
		QuotaResetPeriod: SubscriptionResetDaily,
	}
	seedSubscriptionResetPlan(t, plan)
	seedSubscriptionResetPlan(t, otherPlan)

	activeEnd := now + 30*24*3600
	expiredEnd := now - 1
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9201, UserId: 101, PlanId: plan.Id, AmountTotal: 1000, AmountUsed: 300, StartTime: now - 3600, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 120})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9202, UserId: 101, PlanId: plan.Id, AmountTotal: 1000, AmountUsed: 500, StartTime: now - 3600, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 120})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9203, UserId: 101, PlanId: otherPlan.Id, AmountTotal: 100, AmountUsed: 60, StartTime: now - 3600, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 120})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9204, UserId: 101, PlanId: plan.Id, AmountTotal: 1000, AmountUsed: 700, StartTime: now - 7200, EndTime: expiredEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now - 10})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9205, UserId: 102, PlanId: plan.Id, AmountTotal: 1000, AmountUsed: 800, StartTime: now - 3600, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 120})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9206, UserId: 101, PlanId: plan.Id, AmountTotal: 1000, AmountUsed: 900, StartTime: now - 3600, EndTime: activeEnd, Status: "cancelled", LastResetTime: now - 3600, NextResetTime: now + 120})

	beforeReset := GetDBTimestamp()
	result, err := AdminResetUserSubscriptionsByPlan(101, plan.Id, true)
	afterReset := GetDBTimestamp()

	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Equal(t, plan.Id, result.PlanId)
	assert.Equal(t, 2, result.MatchedCount)
	assert.Equal(t, 2, result.ResetCount)
	assert.Equal(t, 1, result.UserCount)
	assert.Equal(t, []int{101}, result.AffectedUserIds)
	assert.True(t, result.AdvanceResetTime)

	for _, id := range []int{9201, 9202} {
		sub := getSubscriptionResetSub(t, id)
		assert.Zero(t, sub.AmountUsed)
		assert.GreaterOrEqual(t, sub.LastResetTime, beforeReset)
		assert.LessOrEqual(t, sub.LastResetTime, afterReset)
		assert.Equal(t, calcNextResetTime(time.Unix(sub.LastResetTime, 0), plan, sub.EndTime), sub.NextResetTime)
	}
	assert.EqualValues(t, 60, getSubscriptionResetSub(t, 9203).AmountUsed)
	assert.EqualValues(t, 700, getSubscriptionResetSub(t, 9204).AmountUsed)
	assert.EqualValues(t, 800, getSubscriptionResetSub(t, 9205).AmountUsed)
	assert.EqualValues(t, 900, getSubscriptionResetSub(t, 9206).AmountUsed)
}

func TestAdminResetUserSubscriptionsByPlanKeepsResetTimes(t *testing.T) {
	truncateTables(t)

	now := GetDBTimestamp()
	plan := &SubscriptionPlan{
		Id:               9301,
		Title:            "Team",
		PriceAmount:      20,
		DurationUnit:     SubscriptionDurationMonth,
		DurationValue:    1,
		TotalAmount:      2000,
		QuotaResetPeriod: SubscriptionResetMonthly,
	}
	seedSubscriptionResetPlan(t, plan)

	lastReset := now - 86400
	nextReset := now + 86400
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9302, UserId: 201, PlanId: plan.Id, AmountTotal: 2000, AmountUsed: 1200, StartTime: now - 172800, EndTime: now + 30*24*3600, Status: "active", LastResetTime: lastReset, NextResetTime: nextReset})

	result, err := AdminResetUserSubscriptionsByPlan(201, plan.Id, false)

	require.NoError(t, err)
	assert.False(t, result.AdvanceResetTime)
	sub := getSubscriptionResetSub(t, 9302)
	assert.Zero(t, sub.AmountUsed)
	assert.Equal(t, lastReset, sub.LastResetTime)
	assert.Equal(t, nextReset, sub.NextResetTime)
}

func TestAdminResetUserSubscriptionsByPlanNoActiveMatchReturnsError(t *testing.T) {
	truncateTables(t)

	now := GetDBTimestamp()
	plan := &SubscriptionPlan{
		Id:            9401,
		Title:         "Expired",
		PriceAmount:   10,
		DurationUnit:  SubscriptionDurationMonth,
		DurationValue: 1,
		TotalAmount:   1000,
	}
	seedSubscriptionResetPlan(t, plan)
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9402, UserId: 301, PlanId: plan.Id, AmountTotal: 1000, AmountUsed: 500, StartTime: now - 7200, EndTime: now - 1, Status: "active"})

	result, err := AdminResetUserSubscriptionsByPlan(301, plan.Id, true)

	require.Error(t, err)
	assert.Nil(t, result)
	assert.True(t, strings.Contains(err.Error(), "This user has no active subscription to this plan"))
}

func TestAdminResetPlanSubscriptionsResetsAllActiveUsers(t *testing.T) {
	truncateTables(t)

	now := GetDBTimestamp()
	plan := &SubscriptionPlan{
		Id:               9501,
		Title:            "Business",
		PriceAmount:      30,
		DurationUnit:     SubscriptionDurationMonth,
		DurationValue:    1,
		TotalAmount:      3000,
		QuotaResetPeriod: SubscriptionResetNever,
	}
	seedSubscriptionResetPlan(t, plan)

	activeEnd := now + 30*24*3600
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9502, UserId: 401, PlanId: plan.Id, AmountTotal: 3000, AmountUsed: 1000, StartTime: now - 3600, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 10})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9503, UserId: 401, PlanId: plan.Id, AmountTotal: 3000, AmountUsed: 1100, StartTime: now - 3500, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 10})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9504, UserId: 402, PlanId: plan.Id, AmountTotal: 3000, AmountUsed: 1200, StartTime: now - 3400, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 10})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9505, UserId: 403, PlanId: plan.Id, AmountTotal: 3000, AmountUsed: 1300, StartTime: now - 7200, EndTime: now - 1, Status: "active", LastResetTime: now - 3600, NextResetTime: now - 10})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9506, UserId: 404, PlanId: plan.Id, AmountTotal: 3000, AmountUsed: 1400, StartTime: now - 3600, EndTime: activeEnd, Status: "cancelled", LastResetTime: now - 3600, NextResetTime: now + 10})

	result, err := AdminResetPlanSubscriptions(plan.Id, true)

	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Equal(t, 3, result.MatchedCount)
	assert.Equal(t, 3, result.ResetCount)
	assert.Equal(t, 2, result.UserCount)
	assert.Equal(t, []int{401, 402}, result.AffectedUserIds)
	for _, id := range []int{9502, 9503, 9504} {
		sub := getSubscriptionResetSub(t, id)
		assert.Zero(t, sub.AmountUsed)
		assert.Zero(t, sub.LastResetTime)
		assert.Zero(t, sub.NextResetTime)
	}
	assert.EqualValues(t, 1300, getSubscriptionResetSub(t, 9505).AmountUsed)
	assert.EqualValues(t, 1400, getSubscriptionResetSub(t, 9506).AmountUsed)
}

func TestAdminResetPlanSubscriptionsNoMatchSucceeds(t *testing.T) {
	truncateTables(t)

	plan := &SubscriptionPlan{
		Id:            9601,
		Title:         "Empty",
		PriceAmount:   10,
		DurationUnit:  SubscriptionDurationMonth,
		DurationValue: 1,
		TotalAmount:   1000,
	}
	seedSubscriptionResetPlan(t, plan)

	result, err := AdminResetPlanSubscriptions(plan.Id, true)

	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Zero(t, result.MatchedCount)
	assert.Zero(t, result.ResetCount)
	assert.Zero(t, result.UserCount)
	assert.Empty(t, result.AffectedUserIds)
}

func TestAdminExtendUserSubscription(t *testing.T) {
	truncateTables(t)
	require.NoError(t, PurgeSubscriptionPlanCache())

	now := GetDBTimestamp()
	// Seed dates are computed from now, never hardcoded: the first Monday 00:00
	// (local) at least 20 days out keeps every seeded date in the future no
	// matter when the test runs.
	day := time.Unix(now+20*86400, 0)
	for day.Weekday() != time.Monday {
		day = day.AddDate(0, 0, 1)
	}
	monday := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.Local)
	shortEnd := monday.AddDate(0, 0, 2).Add(10 * time.Hour)                      // Wednesday 10:00
	oldEnd := monday.AddDate(0, 0, 11).Add(10*time.Hour + 30*time.Minute).Unix() // next Thursday 10:30
	newMonthEnd := time.Unix(oldEnd, 0).AddDate(0, 1, 0).Unix()                  // one calendar month later
	staleMonday := monday.AddDate(0, 0, -21)                                     // the Monday three weeks before

	planSeq := 0
	seedPlan := func(t *testing.T, mutate func(*SubscriptionPlan)) *SubscriptionPlan {
		t.Helper()
		planSeq++
		plan := &SubscriptionPlan{
			Id:            97100 + planSeq,
			Title:         "Extend",
			PriceAmount:   10,
			DurationUnit:  SubscriptionDurationMonth,
			DurationValue: 1,
		}
		if mutate != nil {
			mutate(plan)
		}
		seedSubscriptionResetPlan(t, plan)
		return plan
	}
	subSeq := 0
	seedSub := func(t *testing.T, planId int, mutate func(*UserSubscription)) *UserSubscription {
		t.Helper()
		subSeq++
		sub := &UserSubscription{
			Id:        97200 + subSeq,
			UserId:    701,
			PlanId:    planId,
			StartTime: now - 86400,
			EndTime:   oldEnd,
			Status:    "active",
		}
		if mutate != nil {
			mutate(sub)
		}
		seedSubscriptionResetSub(t, sub)
		return sub
	}
	seedTotalQuotaPair := func(t *testing.T) *UserSubscription {
		t.Helper()
		plan := seedPlan(t, func(p *SubscriptionPlan) { p.TotalAmount = 1000 })
		return seedSub(t, plan.Id, func(s *UserSubscription) { s.AmountTotal = 3000; s.AmountUsed = 1200 })
	}

	for _, tc := range []struct {
		name string
		run  func(t *testing.T)
	}{
		{
			name: "total quota plan adds one period of quota",
			run: func(t *testing.T) {
				sub := seedTotalQuotaPair(t)
				result, err := AdminExtendUserSubscription(sub.Id, nil)
				require.NoError(t, err)
				require.NotNil(t, result)
				assert.True(t, result.Applied)
				assert.Equal(t, newMonthEnd, result.EndTimeAfter)
				stored := getSubscriptionResetSub(t, sub.Id)
				assert.EqualValues(t, 4000, stored.AmountTotal)
				assert.EqualValues(t, 1200, stored.AmountUsed)
				assert.Zero(t, stored.NextResetTime)
				assert.Equal(t, "active", stored.Status)
				assert.EqualValues(t, 1000, result.QuotaAdded)
				require.NotNil(t, result.Subscription)
				assert.Equal(t, newMonthEnd, result.Subscription.EndTime)
			},
		},
		{
			name: "unlimited plan does not add quota",
			run: func(t *testing.T) {
				plan := seedPlan(t, nil)
				sub := seedSub(t, plan.Id, func(s *UserSubscription) { s.AmountUsed = 500 })
				result, err := AdminExtendUserSubscription(sub.Id, nil)
				require.NoError(t, err)
				require.NotNil(t, result)
				assert.True(t, result.Applied)
				assert.Greater(t, result.EndTimeAfter, result.EndTimeBefore)
				stored := getSubscriptionResetSub(t, sub.Id)
				assert.Zero(t, stored.AmountTotal)
				assert.Zero(t, result.QuotaAdded)
			},
		},
		{
			name: "unlimited subscription stays unlimited when the plan later sets a total",
			run: func(t *testing.T) {
				plan := seedPlan(t, func(p *SubscriptionPlan) { p.TotalAmount = 1000 })
				sub := seedSub(t, plan.Id, nil)
				result, err := AdminExtendUserSubscription(sub.Id, nil)
				require.NoError(t, err)
				require.NotNil(t, result)
				assert.True(t, result.Applied)
				stored := getSubscriptionResetSub(t, sub.Id)
				assert.Zero(t, stored.AmountTotal)
				assert.Zero(t, result.QuotaAdded)
			},
		},
		{
			name: "weekly reset plan keeps its reset schedule",
			run: func(t *testing.T) {
				plan := seedPlan(t, func(p *SubscriptionPlan) { p.TotalAmount = 1000000000; p.QuotaResetPeriod = SubscriptionResetWeekly })
				sub := seedSub(t, plan.Id, func(s *UserSubscription) {
					s.AmountTotal = 1000000000
					s.AmountUsed = 400000000
					s.LastResetTime = monday.Unix()
					s.NextResetTime = monday.AddDate(0, 0, 7).Unix()
				})
				result, err := AdminExtendUserSubscription(sub.Id, nil)
				require.NoError(t, err)
				require.NotNil(t, result)
				assert.True(t, result.Applied)
				assert.Equal(t, newMonthEnd, result.EndTimeAfter)
				stored := getSubscriptionResetSub(t, sub.Id)
				assert.EqualValues(t, 1000000000, stored.AmountTotal)
				assert.EqualValues(t, 400000000, stored.AmountUsed)
				assert.Equal(t, monday.AddDate(0, 0, 7).Unix(), stored.NextResetTime)
				assert.Zero(t, result.QuotaAdded)
			},
		},
		{
			name: "weekly reset plan recovers the boundary cut by the old end time",
			run: func(t *testing.T) {
				plan := seedPlan(t, func(p *SubscriptionPlan) { p.TotalAmount = 1000000000; p.QuotaResetPeriod = SubscriptionResetWeekly })
				sub := seedSub(t, plan.Id, func(s *UserSubscription) {
					s.EndTime = shortEnd.Unix()
					s.AmountUsed = 400000000
					s.LastResetTime = monday.Unix()
					s.NextResetTime = 0
				})
				result, err := AdminExtendUserSubscription(sub.Id, nil)
				require.NoError(t, err)
				require.NotNil(t, result)
				assert.True(t, result.Applied)
				stored := getSubscriptionResetSub(t, sub.Id)
				assert.Equal(t, monday.AddDate(0, 0, 7).Unix(), stored.NextResetTime)
				assert.Equal(t, monday.Unix(), stored.LastResetTime)
				assert.EqualValues(t, 400000000, stored.AmountUsed)
				require.NoError(t, maybeResetUserSubscriptionWithPlanTx(DB, &stored, plan, monday.AddDate(0, 0, 7).Add(time.Second).Unix()))
				assert.Zero(t, stored.AmountUsed)
				assert.Equal(t, monday.AddDate(0, 0, 7).Unix(), stored.LastResetTime)
				assert.Equal(t, monday.AddDate(0, 0, 14).Unix(), stored.NextResetTime)
			},
		},
		{
			name: "weekly reset plan leaves a zero next reset time from another cause",
			run: func(t *testing.T) {
				plan := seedPlan(t, func(p *SubscriptionPlan) { p.TotalAmount = 1000000000; p.QuotaResetPeriod = SubscriptionResetWeekly })
				sub := seedSub(t, plan.Id, func(s *UserSubscription) {
					s.AmountUsed = 400000000
					s.LastResetTime = staleMonday.Unix()
					s.NextResetTime = 0
				})
				result, err := AdminExtendUserSubscription(sub.Id, nil)
				require.NoError(t, err)
				require.NotNil(t, result)
				assert.True(t, result.Applied)
				assert.Equal(t, newMonthEnd, result.EndTimeAfter)
				stored := getSubscriptionResetSub(t, sub.Id)
				assert.Zero(t, stored.NextResetTime)
				assert.Equal(t, staleMonday.Unix(), stored.LastResetTime)
				assert.EqualValues(t, 400000000, stored.AmountUsed)
			},
		},
		{
			name: "custom duration extends by fixed seconds",
			run: func(t *testing.T) {
				plan := seedPlan(t, func(p *SubscriptionPlan) {
					p.DurationUnit = SubscriptionDurationCustom
					p.CustomSeconds = 3600
					p.TotalAmount = 100
				})
				sub := seedSub(t, plan.Id, nil)
				result, err := AdminExtendUserSubscription(sub.Id, nil)
				require.NoError(t, err)
				require.NotNil(t, result)
				assert.True(t, result.Applied)
				assert.EqualValues(t, 3600, result.EndTimeAfter-result.EndTimeBefore)
			},
		},
		{
			name: "matching expected end time extends",
			run: func(t *testing.T) {
				sub := seedTotalQuotaPair(t)
				result, err := AdminExtendUserSubscription(sub.Id, &oldEnd)
				require.NoError(t, err)
				require.NotNil(t, result)
				assert.True(t, result.Applied)
			},
		},
		{
			name: "mismatched expected end time writes nothing",
			run: func(t *testing.T) {
				sub := seedTotalQuotaPair(t)
				before := getSubscriptionResetSub(t, sub.Id)
				expected := oldEnd + 1
				result, err := AdminExtendUserSubscription(sub.Id, &expected)
				require.NoError(t, err)
				require.NotNil(t, result)
				assert.False(t, result.Applied)
				assert.Equal(t, oldEnd, result.EndTimeBefore)
				assert.Equal(t, oldEnd, result.EndTimeAfter)
				assert.Zero(t, result.QuotaAdded)
				require.NotNil(t, result.Subscription)
				assert.Equal(t, oldEnd, result.Subscription.EndTime)
				assert.Equal(t, before, getSubscriptionResetSub(t, sub.Id))
			},
		},
		{
			name: "same expected end time extends only once",
			run: func(t *testing.T) {
				sub := seedTotalQuotaPair(t)
				first, err := AdminExtendUserSubscription(sub.Id, &oldEnd)
				require.NoError(t, err)
				require.NotNil(t, first)
				assert.True(t, first.Applied)
				second, err := AdminExtendUserSubscription(sub.Id, &oldEnd)
				require.NoError(t, err)
				require.NotNil(t, second)
				assert.False(t, second.Applied)
				stored := getSubscriptionResetSub(t, sub.Id)
				assert.Equal(t, newMonthEnd, stored.EndTime)
				assert.EqualValues(t, 4000, stored.AmountTotal)
				assert.Equal(t, first.EndTimeAfter, second.EndTimeBefore)
				assert.Equal(t, first.EndTimeAfter, second.EndTimeAfter)
			},
		},
		{
			name: "past end time with active status is rejected",
			run: func(t *testing.T) {
				plan := seedPlan(t, nil)
				sub := seedSub(t, plan.Id, func(s *UserSubscription) { s.EndTime = now - 1 })
				before := getSubscriptionResetSub(t, sub.Id)
				result, err := AdminExtendUserSubscription(sub.Id, nil)
				require.ErrorIs(t, err, ErrSubscriptionExpired)
				assert.Nil(t, result)
				assert.Equal(t, before, getSubscriptionResetSub(t, sub.Id))
			},
		},
		{
			name: "expired status is rejected",
			run: func(t *testing.T) {
				plan := seedPlan(t, nil)
				sub := seedSub(t, plan.Id, func(s *UserSubscription) { s.Status = "expired" })
				before := getSubscriptionResetSub(t, sub.Id)
				result, err := AdminExtendUserSubscription(sub.Id, nil)
				require.ErrorIs(t, err, ErrSubscriptionExpired)
				assert.Nil(t, result)
				assert.Equal(t, before, getSubscriptionResetSub(t, sub.Id))
			},
		},
		{
			name: "cancelled status is rejected",
			run: func(t *testing.T) {
				plan := seedPlan(t, nil)
				sub := seedSub(t, plan.Id, func(s *UserSubscription) { s.Status = "cancelled" })
				before := getSubscriptionResetSub(t, sub.Id)
				result, err := AdminExtendUserSubscription(sub.Id, nil)
				require.ErrorIs(t, err, ErrSubscriptionCancelled)
				assert.Nil(t, result)
				assert.Equal(t, before, getSubscriptionResetSub(t, sub.Id))
			},
		},
		{
			name: "missing subscription is rejected",
			run: func(t *testing.T) {
				result, err := AdminExtendUserSubscription(99999999, nil)
				require.ErrorIs(t, err, ErrSubscriptionNotFound)
				assert.Nil(t, result)
			},
		},
		{
			name: "missing plan is rejected",
			run: func(t *testing.T) {
				plan := seedPlan(t, func(p *SubscriptionPlan) { p.TotalAmount = 1000 })
				sub := seedSub(t, plan.Id, func(s *UserSubscription) { s.AmountTotal = 3000; s.AmountUsed = 1200 })
				require.NoError(t, DB.Where("id = ?", plan.Id).Delete(&SubscriptionPlan{}).Error)
				require.NoError(t, PurgeSubscriptionPlanCache())
				before := getSubscriptionResetSub(t, sub.Id)
				result, err := AdminExtendUserSubscription(sub.Id, nil)
				require.ErrorIs(t, err, ErrSubscriptionPlanDuration)
				assert.Nil(t, result)
				assert.Equal(t, before, getSubscriptionResetSub(t, sub.Id))
			},
		},
		{
			name: "plan without a valid duration is rejected",
			run: func(t *testing.T) {
				plan := seedPlan(t, func(p *SubscriptionPlan) {
					p.DurationUnit = SubscriptionDurationCustom
					p.CustomSeconds = 0
				})
				sub := seedSub(t, plan.Id, nil)
				before := getSubscriptionResetSub(t, sub.Id)
				result, err := AdminExtendUserSubscription(sub.Id, nil)
				require.ErrorIs(t, err, ErrSubscriptionPlanDuration)
				assert.Nil(t, result)
				assert.Equal(t, before, getSubscriptionResetSub(t, sub.Id))
			},
		},
		{
			name: "quota overflow is rejected",
			run: func(t *testing.T) {
				plan := seedPlan(t, func(p *SubscriptionPlan) { p.TotalAmount = 10 })
				sub := seedSub(t, plan.Id, func(s *UserSubscription) { s.AmountTotal = math.MaxInt64 - 5 })
				before := getSubscriptionResetSub(t, sub.Id)
				result, err := AdminExtendUserSubscription(sub.Id, nil)
				require.ErrorIs(t, err, ErrSubscriptionQuotaOverflow)
				assert.Nil(t, result)
				after := getSubscriptionResetSub(t, sub.Id)
				assert.Equal(t, before, after)
				assert.EqualValues(t, math.MaxInt64-5, after.AmountTotal)
			},
		},
		{
			name: "invalid id is rejected",
			run: func(t *testing.T) {
				result, err := AdminExtendUserSubscription(0, nil)
				require.Error(t, err)
				assert.Nil(t, result)
			},
		},
	} {
		t.Run(tc.name, tc.run)
	}
}

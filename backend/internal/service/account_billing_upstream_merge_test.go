//go:build unit

package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/accountbilling"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type renewalCompositePoolRepo struct{ compositePoolTestRepo }

func (r *renewalCompositePoolRepo) ListModelAvailabilityCandidates(_ context.Context, groupID *int64, platforms []string, includeGrouped bool) ([]Account, error) {
	var accounts []Account
	for _, platform := range platforms {
		for _, account := range r.listByPlatform(platform) {
			if includeGrouped || account.matchesSchedulingGroup(groupID) {
				accounts = append(accounts, account)
			}
		}
	}
	return accounts, nil
}

func TestAccountRenewalCompositePoolSkipsExpiredPlatformAndRestoresAfterPayment(t *testing.T) {
	for _, cached := range []bool{false, true} {
		for _, gateway := range []string{"generic", "openai"} {
			t.Run(gateway+map[bool]string{false: "/database", true: "/snapshot"}[cached], func(t *testing.T) {
				platforms := []string{PlatformOpenAI, PlatformDeepseek}
				ctx := WithCompositeCandidatePlatforms(context.Background(), platforms)
				groupID := int64(7)
				repo := &renewalCompositePoolRepo{compositePoolTestRepo{accounts: []Account{
					compositePoolTestAccount(1, PlatformOpenAI, groupID, 1, nil),
					compositePoolTestAccount(2, PlatformDeepseek, groupID, 1, nil),
				}}}
				store := &renewalAccessStoreStub{states: map[int64]accountbilling.AccessState{1: {Expired: true}}}
				guard := NewAccountRenewalGuard(store)
				var snapshot *SchedulerSnapshotService
				if cached {
					snapshot = NewSchedulerSnapshotService(nil, nil, repo, nil, nil)
					snapshot.SetAccountRenewalGuard(guard)
				}
				generic := &GatewayService{accountRepo: repo, schedulerSnapshot: snapshot, accountRenewalGuard: guard}
				openai := &OpenAIGatewayService{accountRepo: repo, schedulerSnapshot: snapshot, accountRenewalGuard: guard}
				list := generic.listSchedulableAccountsForCompositePool
				if gateway == "openai" {
					list = openai.listSchedulableAccountsForCompositePool
				}
				accounts, err := list(ctx, &groupID, platforms)
				require.NoError(t, err)
				require.Len(t, accounts, 1)
				require.Equal(t, int64(2), accounts[0].ID)

				store.states[2] = accountbilling.AccessState{Expired: true}
				_, err = list(ctx, &groupID, platforms)
				require.ErrorIs(t, err, ErrAccountRenewalExpired)

				delete(store.states, 1)
				accounts, err = list(ctx, &groupID, platforms)
				require.NoError(t, err)
				require.Len(t, accounts, 1)
				require.Equal(t, int64(1), accounts[0].ID)

				store.err = errors.New("billing database unavailable")
				_, err = list(ctx, &groupID, platforms)
				require.ErrorContains(t, err, "billing database unavailable")
			})
		}
	}
}

func TestAccountRenewalSelectionPreservesGroupIsolationAndReleasesSlots(t *testing.T) {
	ctx := context.Background()
	groupID := int64(7)
	for _, gateway := range []string{"generic", "openai"} {
		t.Run(gateway, func(t *testing.T) {
			account := compositePoolTestAccount(1, PlatformOpenAI, 8, 1, nil)
			store := &renewalAccessStoreStub{states: map[int64]accountbilling.AccessState{}}
			guard := NewAccountRenewalGuard(store)
			cfg := &config.Config{RunMode: config.RunModeSimple, SimpleMode: config.SimpleModeConfig{GroupIsolation: true}}
			cache := &snapshotHydrationCache{accounts: map[int64]*Account{1: &account}}
			snapshot := NewSchedulerSnapshotService(cache, nil, nil, nil, cfg)
			snapshot.SetAccountRenewalGuard(guard)
			generic := &GatewayService{schedulerSnapshot: snapshot, accountRenewalGuard: guard}
			openai := &OpenAIGatewayService{schedulerSnapshot: snapshot, accountRenewalGuard: guard}
			selectAccount := func(release func()) (*AccountSelectionResult, error) {
				if gateway == "openai" {
					return openai.newAcquiredSelectionResult(ctx, &groupID, &account, release)
				}
				return generic.newSelectionResult(ctx, &groupID, &account, true, release, nil)
			}
			released := 0
			release := func() { released++ }
			_, err := selectAccount(release)
			require.ErrorIs(t, err, ErrNoAvailableAccounts)
			require.Equal(t, 1, released)

			account.GroupIDs = []int64{groupID}
			store.states[1] = accountbilling.AccessState{Expired: true}
			_, err = selectAccount(release)
			require.ErrorIs(t, err, ErrAccountRenewalExpired)
			require.Equal(t, 2, released)

			delete(store.states, 1)
			selection, err := selectAccount(release)
			require.NoError(t, err)
			require.Equal(t, int64(1), selection.Account.ID)
			require.Equal(t, 2, released)
			selection.ReleaseFunc()
			require.Equal(t, 3, released)
		})
	}
}

func TestBatchImageRenewalAndSimpleModeGroupIsolation(t *testing.T) {
	store := &renewalAccessStoreStub{states: map[int64]accountbilling.AccessState{1: {Expired: true}}}
	svc := &BatchImagePublicService{
		Config: &config.Config{RunMode: config.RunModeSimple, SimpleMode: config.SimpleModeConfig{GroupIsolation: true}},
		AccountRepo: &publicBatchImageAccountRepo{accounts: []Account{
			{ID: 1, Platform: PlatformGemini},
			{ID: 2, Platform: PlatformGemini, GroupIDs: []int64{7}},
			{ID: 3, Platform: PlatformGemini},
		}},
		accountRenewalGuard: NewAccountRenewalGuard(store),
	}
	accounts, err := svc.listCandidateAccounts(context.Background(), nil, PlatformGemini)
	require.NoError(t, err)
	require.Len(t, accounts, 1)
	require.Equal(t, int64(3), accounts[0].ID)
	delete(store.states, 1)
	accounts, err = svc.listCandidateAccounts(context.Background(), nil, PlatformGemini)
	require.NoError(t, err)
	require.Len(t, accounts, 2)
	require.Equal(t, int64(1), accounts[0].ID)
	require.Equal(t, int64(3), accounts[1].ID)
}

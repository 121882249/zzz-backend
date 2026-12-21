package repository

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestImageReceiptStoreLifecycle(t *testing.T) {
	r := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: r.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	a, ok := NewTokenProImageTurnStore(client).(service.TokenProImageCallStore)
	require.True(t, ok)
	b, ok := NewTokenProImageTurnStore(client).(service.TokenProImageCallStore)
	require.True(t, ok)
	ctx := context.Background()
	key := service.TokenProImageTurnKey(&service.APIKey{ID: 7, UserID: 8, Key: "fixture"}, "turn")
	call := service.TokenProImageCall{CallID: "call_tp_receipt_" + strings.Repeat("a", 32), RequestHash: "req-A", PromptHash: "prompt", Action: "generate"}
	prepared, err := a.PrepareCall(ctx, key, call)
	require.NoError(t, err)
	require.Equal(t, "pending", prepared.State)
	retry := call
	retry.CallID = "call_tp_receipt_" + strings.Repeat("b", 32)
	got, err := b.PrepareCall(ctx, key, retry)
	require.NoError(t, err)
	require.Equal(t, prepared, got, "a retried dispatch reuses the call ID across replicas")
	retry.RequestHash = "req-B"
	_, err = b.PrepareCall(ctx, key, retry)
	require.ErrorIs(t, err, service.ErrImageTurnConflict)
	_, err = a.ClaimCall(ctx, key, "wrong-prompt", "generate")
	require.ErrorIs(t, err, service.ErrImageTurnConflict)
	_, err = a.ClaimCall(ctx, key, "prompt", "edit")
	require.ErrorIs(t, err, service.ErrImageTurnConflict)
	var winners atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, claimErr := b.ClaimCall(ctx, key, "prompt", "generate")
			if claimErr == nil && id == call.CallID {
				winners.Add(1)
			}
		}()
	}
	wg.Wait()
	require.Equal(t, int32(1), winners.Load(), "duplicate Images requests must not generate twice")
	require.NoError(t, a.FinishCall(ctx, key, call.CallID, true))
	require.NoError(t, a.FinishCall(ctx, key, call.CallID, true))
	require.ErrorIs(t, a.FinishCall(ctx, key, call.CallID, false), service.ErrImageTurnConflict)
	state, err := b.CallResult(ctx, key, call.CallID)
	require.NoError(t, err)
	require.Equal(t, "succeeded", state)
	_, err = b.CallResult(ctx, key+"other-key-or-turn", call.CallID)
	require.ErrorIs(t, err, service.ErrImageTurnMissing)
	_, err = b.ClaimCall(ctx, key, "prompt", "generate")
	require.ErrorIs(t, err, service.ErrImageTurnConflict)
	_, err = a.PrepareCall(ctx, key, retry)
	require.NoError(t, err, "a new user request may start after the preceding generation finished")
	_, err = b.ClaimCall(ctx, key, "prompt", "generate")
	require.NoError(t, err)
	require.NoError(t, b.FinishCall(ctx, key, retry.CallID, false))
	state, err = a.CallResult(ctx, key, retry.CallID)
	require.NoError(t, err)
	require.Equal(t, "failed", state)
	state, err = a.CallResult(ctx, key, call.CallID)
	require.NoError(t, err)
	require.Equal(t, "succeeded", state, "later calls must not overwrite earlier completion records")
	r.FastForward(31 * time.Minute)
	_, err = a.CallResult(ctx, key, call.CallID)
	require.ErrorIs(t, err, service.ErrImageTurnMissing)
	id, err := a.ClaimCall(ctx, "legacy-turn-without-receipts", "prompt", "generate")
	require.NoError(t, err)
	require.Empty(t, id)
}

func TestChatImageReceiptHonorsExistingClaims(t *testing.T) {
	r := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: r.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	turn := NewTokenProImageTurnStore(client)
	legacy, ok := turn.(service.TokenProImageCallStore)
	require.True(t, ok)
	chat, ok := turn.(service.TokenProChatImageCallStore)
	require.True(t, ok)
	ctx := context.Background()
	key := service.TokenProImageTurnKey(&service.APIKey{ID: 7, UserID: 8, Key: "fixture"}, "turn")
	old := service.TokenProImageCall{CallID: "call_tp_receipt_" + strings.Repeat("a", 32), RequestHash: "legacy-body", PromptHash: "prompt", Action: "generate"}
	call := service.TokenProImageCall{CallID: "call_tp_receipt_" + strings.Repeat("b", 32), RequestHash: "image-fingerprint", PromptHash: "prompt", Action: "generate", State: "running", Chat: true}

	_, err := legacy.PrepareCall(ctx, key, old)
	require.NoError(t, err)
	_, err = chat.BeginChatImageCall(ctx, key, call, old.RequestHash)
	require.ErrorIs(t, err, service.ErrImageTurnConflict)
	_, err = legacy.ClaimCall(ctx, key, old.PromptHash, old.Action)
	require.NoError(t, err)
	require.NoError(t, legacy.FinishCall(ctx, key, old.CallID, true))
	_, err = chat.BeginChatImageCall(ctx, key, call, old.RequestHash)
	require.ErrorIs(t, err, service.ErrImageReceiptNotReady, "a completed legacy request must not be charged again")

	id, err := chat.BeginChatImageCall(ctx, key, call, "different-body")
	require.NoError(t, err)
	require.Equal(t, call.CallID, id)
	_, err = legacy.PrepareCall(ctx, key, old)
	require.ErrorIs(t, err, service.ErrImageTurnConflict)
	require.NoError(t, chat.FinishChatImageCall(ctx, key, call, &service.TokenProChatImageResult{URL: "https://example.com/fixture.png"}))
	result, running, err := chat.ChatImageCallResult(ctx, key+"other-key-or-turn", call)
	require.NoError(t, err)
	require.False(t, running)
	require.Nil(t, result)
	r.FastForward(service.TokenProImageTurnTTL + time.Second)
	id, err = chat.BeginChatImageCall(ctx, key, call, old.RequestHash)
	require.NoError(t, err)
	require.Equal(t, call.CallID, id, "expired receipts must not hold the turn forever")
}

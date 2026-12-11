package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type observedChatImageTurnStore struct {
	service.TokenProImageTurnStore
	service.TokenProImageCallStore
	service.TokenProChatImageCallStore
	waiting chan struct{}
}

func (s *observedChatImageTurnStore) ChatImageCallResult(ctx context.Context, key string, call service.TokenProImageCall) (*service.TokenProChatImageResult, bool, error) {
	result, running, err := s.TokenProChatImageCallStore.ChatImageCallResult(ctx, key, call)
	if running {
		select {
		case s.waiting <- struct{}{}:
		default:
		}
	}
	return result, running, err
}

func TestTokenProChatImageReconnectReplaysWithoutChargingAgain(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rdb := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: rdb.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	turns := repository.NewTokenProImageTurnStore(client)
	store := &observedChatImageTurnStore{TokenProImageTurnStore: turns,
		TokenProImageCallStore: turns.(service.TokenProImageCallStore), TokenProChatImageCallStore: turns.(service.TokenProChatImageCallStore),
		waiting: make(chan struct{}, 1)}
	key := tokenProChatImageKey()
	const imageURL = "https://tokenpro.work/cat.png"
	const original = `{"input":"猫","stream":true}`
	const retry = `{"input":"猫","stream":true,"metadata":{"reconnect":"1"}}`
	var generated, billed atomic.Int32
	var enteredOnce sync.Once
	entered, release := make(chan struct{}), make(chan struct{})
	h := &OpenAIGatewayHandler{
		chatImageGenerate: func(ctx context.Context, _ *gin.Context, _ *service.APIKey, _ string, in *service.TokenProChatImageRequest) (*tokenProChatImageGenerated, error) {
			generated.Add(1)
			switch in.Prompt {
			case "猫":
				enteredOnce.Do(func() { close(entered) })
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-release:
				}
			case "重试失败":
				return nil, errors.New("test upstream failure")
			}
			return &tokenProChatImageGenerated{
				Bytes: []byte("image"), ContentType: "image/png",
				Result: &service.OpenAIForwardResult{ImageCount: 1}, Account: &service.Account{ID: 1},
			}, nil
		},
		chatImagePublish:     func(context.Context, string, []byte) (string, error) { return imageURL, nil },
		chatImageRecordUsage: func(*service.OpenAIRecordUsageInput) { billed.Add(1) },
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	run := func(body, turn string, stream bool) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body)).WithContext(ctx)
		c.Set(service.TokenProNativeImagesContextKey, true)
		c.Set(service.TokenProImageTurnContextKey, &service.TokenProPendingImageTurn{Store: store, TurnID: turn})
		started := false
		h.dispatchTokenProNativeImage(c, key, "gpt-image-2.5-flare", service.PlatformOpenAI, []byte(body), stream, &started)
		return rec
	}
	first := make(chan *httptest.ResponseRecorder, 1)
	go func() { first <- run(original, "turn", true) }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("upstream generation did not start")
	}
	reconnected := make(chan *httptest.ResponseRecorder, 1)
	go func() { reconnected <- run(retry, "turn", true) }()
	select {
	case <-store.waiting:
	case <-ctx.Done():
		t.Fatal("retry did not join the original request")
	}
	busy := run(`{"input":"另一只猫"}`, "turn", false)
	require.Equal(t, http.StatusConflict, busy.Code)
	close(release)
	for _, rec := range []*httptest.ResponseRecorder{<-first, <-reconnected, run(retry, "turn", false)} {
		require.Equal(t, http.StatusOK, rec.Code)
		require.Contains(t, rec.Body.String(), imageURL)
	}
	require.Equal(t, int32(1), generated.Load())
	require.Equal(t, int32(1), billed.Load())

	// A failure releases only its own claim. The same image can be attempted
	// again, and completing a different prompt cannot erase the cat's result.
	for i := 0; i < 2; i++ {
		failed := run(`{"input":"重试失败"}`, "turn", false)
		require.NotContains(t, failed.Body.String(), imageURL)
	}
	require.Equal(t, int32(3), generated.Load())
	require.Equal(t, int32(1), billed.Load())
	require.Contains(t, run(`{"input":"另一只猫"}`, "turn", false).Body.String(), imageURL)
	require.Contains(t, run(retry, "turn", false).Body.String(), imageURL)
	require.Equal(t, int32(4), generated.Load())
	require.Equal(t, int32(2), billed.Load())
	require.Contains(t, run(original, "new-turn", false).Body.String(), imageURL)
	require.Equal(t, int32(5), generated.Load())
	require.Equal(t, int32(3), billed.Load())
}

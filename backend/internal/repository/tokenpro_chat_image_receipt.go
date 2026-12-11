package repository

import (
	"context"
	"encoding/json"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (s *redisImageTurnStore) BeginChatImageCall(ctx context.Context, key string, call service.TokenProImageCall, legacyHash string) (string, error) {
	data, err := json.Marshal(call)
	if err != nil {
		return "", err
	}
	id, err := s.client.Eval(ctx, `
if redis.call('EXISTS',KEYS[2])==1 then return 'completed' end
local old=redis.call('GET',KEYS[1])
if old then
 local previous=cjson.decode(old)
 if previous.state=='running' or previous.state=='pending' then
  if previous.chat and previous.request_hash==ARGV[2] then return previous.call_id end
  return 'busy'
 end
 if not previous.chat and previous.state=='succeeded' and previous.request_hash==ARGV[3] then
  return 'legacy_completed'
 end
end
redis.call('SET',KEYS[1],ARGV[1],'PX',ARGV[4])
return ARGV[5]`, chatImageCallKeys(key, call.RequestHash), string(data), call.RequestHash, legacyHash,
		service.TokenProImageTurnTTL.Milliseconds(), call.CallID).Text()
	if err != nil {
		return "", err
	}
	switch id {
	case "completed":
		return "", nil
	case "busy":
		return "", service.ErrImageTurnConflict
	case "legacy_completed":
		return "", service.ErrImageReceiptNotReady
	}
	return id, nil
}

func (s *redisImageTurnStore) FinishChatImageCall(ctx context.Context, key string, call service.TokenProImageCall, result *service.TokenProChatImageResult) error {
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	updated, err := s.client.Eval(ctx, `
local old=redis.call('GET',KEYS[1])
if not old then return 0 end
local call=cjson.decode(old)
if not call.chat or call.call_id~=ARGV[1] or call.state~='running' then return 0 end
if ARGV[2]=='null' then
 call.state='failed'
else
 call.state='succeeded'
 redis.call('SET',KEYS[2],ARGV[2],'PX',ARGV[3])
end
redis.call('SET',KEYS[1],cjson.encode(call),'KEEPTTL')
return 1`, chatImageCallKeys(key, call.RequestHash), call.CallID, string(data), service.TokenProImageTurnTTL.Milliseconds()).Int()
	if err != nil {
		return err
	}
	if updated != 1 {
		return service.ErrImageTurnConflict
	}
	return nil
}

func (s *redisImageTurnStore) ChatImageCallResult(ctx context.Context, key string, call service.TokenProImageCall) (*service.TokenProChatImageResult, bool, error) {
	values, err := s.client.MGet(ctx, chatImageCallKeys(key, call.RequestHash)...).Result()
	if err != nil {
		return nil, false, err
	}
	if cached, ok := values[1].(string); ok {
		var result service.TokenProChatImageResult
		err := json.Unmarshal([]byte(cached), &result)
		return &result, false, err
	}
	if call.CallID == "" {
		return nil, false, service.ErrImageReceiptNotReady
	}
	if active, ok := values[0].(string); ok {
		var current service.TokenProImageCall
		if err := json.Unmarshal([]byte(active), &current); err != nil {
			return nil, false, err
		}
		return nil, current.Chat && current.CallID == call.CallID && current.State == "running", nil
	}
	return nil, false, nil
}

func chatImageCallKeys(key, requestHash string) []string {
	return []string{key + ":receipt:active", key + ":receipt:chat-result:" + requestHash}
}

package service

import (
	"context"
	"encoding/json"
	"time"
)

type TokenProChatImageResult struct {
	URL     string `json:"url"`
	Revised string `json:"revised,omitempty"`
}

type TokenProChatImageCallStore interface {
	BeginChatImageCall(ctx context.Context, key string, call TokenProImageCall, legacyHash string) (string, error)
	FinishChatImageCall(ctx context.Context, key string, call TokenProImageCall, result *TokenProChatImageResult) error
	ChatImageCallResult(ctx context.Context, key string, call TokenProImageCall) (*TokenProChatImageResult, bool, error)
}

type TokenProChatImageReceipt struct {
	store TokenProChatImageCallStore
	key   string
	call  TokenProImageCall
	Owner bool
}

// The turn key already scopes the credential, selected group and model. Hash
// the image inputs, so reconnects with different transport metadata can rejoin.
func BeginTokenProChatImageReceipt(ctx context.Context, store TokenProImageCallStore, key string, body []byte, model string, prompt *TokenProChatImageRequest) (*TokenProChatImageReceipt, error) {
	chatStore, ok := store.(TokenProChatImageCallStore)
	if !ok {
		return nil, nil
	}
	payload, err := json.Marshal(prompt)
	if err != nil {
		return nil, err
	}
	action := "generate"
	if prompt.Edit {
		action = "edit"
	}
	call := TokenProImageCall{
		CallID:      tokenProDispatchID("call_tp_receipt_"),
		RequestHash: TokenProImageReceiptHash(append([]byte(model+"\n"), payload...)),
		PromptHash:  TokenProImageReceiptHash([]byte(prompt.Prompt)),
		Action:      action,
		State:       "running",
		Chat:        true,
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	id, err := chatStore.BeginChatImageCall(ctx, key, call, TokenProImageReceiptHash(body))
	if err != nil {
		return nil, err
	}
	owner := id == call.CallID
	call.CallID = id
	return &TokenProChatImageReceipt{store: chatStore, key: key, call: call, Owner: owner}, nil
}

func (r *TokenProChatImageReceipt) Finish(ctx context.Context, result *TokenProChatImageResult) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	return r.store.FinishChatImageCall(ctx, r.key, r.call, result)
}

func (r *TokenProChatImageReceipt) Wait(ctx context.Context) (*TokenProChatImageResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		readCtx, stopRead := context.WithTimeout(ctx, 2*time.Second)
		result, running, err := r.store.ChatImageCallResult(readCtx, r.key, r.call)
		stopRead()
		if err != nil || !running {
			return result, err
		}
		select {
		case <-ctx.Done():
			return nil, ErrImageReceiptNotReady
		case <-ticker.C:
		}
	}
}

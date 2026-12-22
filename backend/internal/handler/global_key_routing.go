package handler

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const tokenProGroupIDHeader = "X-TokenPro-Group-Id"
const tokenProGlobalGroupResolvedContextKey = "tokenpro.global_group_resolved"

// ResolveGlobalKeyForRoute resolves a global key before route-level platform
// dispatch. The regular handlers repeat this request-scoped resolution after
// parsing the body; doing it here ensures /messages, /responses and
// /chat/completions reach the correct protocol adapter instead of defaulting
// to the unbound-key branch.
func (h *GatewayHandler) ResolveGlobalKeyForRoute(c *gin.Context, model string) bool {
	if h == nil || c == nil {
		return false
	}
	apiKey, ok := middleware2.GetAPIKeyFromContext(c)
	if !ok || apiKey == nil || !apiKey.IsGlobal() {
		return true
	}
	if model == "" {
		return true
	}
	writeError := h.errorResponse
	if c.FullPath() == "/v1beta/interactions" {
		writeError = googleRoutingError
	}
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		writeError(c, http.StatusInternalServerError, "api_error", "User context not found")
		return false
	}
	if _, err := resolveGlobalAPIKeyForModel(c, h.gatewayService, apiKey, subject.UserID, model); err != nil {
		respondGlobalKeyRoutingError(c, err, writeError)
		return false
	}
	return true
}

func respondGlobalKeyRoutingError(c *gin.Context, err error, respond func(*gin.Context, int, string, string)) {
	if errors.Is(err, service.ErrImageTurnConflict) || errors.Is(err, service.ErrImageTurnMissing) {
		respond(c, http.StatusConflict, "native_image_turn_conflict", "This turn cannot bind to the selected image route. Start a new turn; no alternate model was used.")
		return
	}
	if errors.Is(err, service.ErrGlobalGroupRequired) {
		respond(c, http.StatusBadRequest, "group_id_required", "全局 Key 请求必须携带有效的分组 ID。请更新 TokenPro 客户端并重新连接。")
		return
	}
	if errors.Is(err, service.ErrNoAvailableAccounts) {
		respond(c, http.StatusServiceUnavailable, "no_available_group", "当前模型没有可用分组或有效订阅。")
		return
	}
	respond(c, http.StatusServiceUnavailable, "routing_error", "Failed to resolve an available group for this model")
}

// resolveGlobalAPIKeyForModel attaches a request-scoped group to a global key
// and leaves all downstream routing and billing code unchanged. Ordinary
// group-scoped keys are returned untouched. The authenticated key in the
// middleware cache is never mutated.
func resolveGlobalAPIKeyForModel(
	c *gin.Context,
	gatewayService *service.GatewayService,
	apiKey *service.APIKey,
	userID int64,
	model string,
) (*service.APIKey, error) {
	rawGroupID := strings.TrimSpace(c.GetHeader(tokenProGroupIDHeader))
	// This is an internal routing hint, not an upstream provider header.
	// Consume it once so downstream adapters can never forward it.
	c.Request.Header.Del(tokenProGroupIDHeader)
	if apiKey == nil || !apiKey.IsGlobal() {
		return apiKey, nil
	}
	// Route-level dispatch and the concrete handler may both resolve a global
	// key. Only a marker created in this request proves that the group was
	// validated. Persisted legacy group_id data on a global key is never trusted.
	if resolved, exists := c.Get(tokenProGlobalGroupResolvedContextKey); exists && resolved == true && apiKey.Group != nil && apiKey.GroupID != nil {
		return apiKey, nil
	}
	if rawGroupID == "" {
		return nil, service.ErrGlobalGroupRequired
	}
	parsed, parseErr := strconv.ParseInt(rawGroupID, 10, 64)
	if parseErr != nil || parsed <= 0 {
		return nil, service.ErrGlobalGroupRequired
	}
	if gatewayService == nil {
		return nil, service.ErrNoAvailableAccounts
	}
	resolved, err := gatewayService.ResolveGlobalGroupForModelWithUserAndGroup(
		c.Request.Context(), apiKey.User, userID, "", nativeImageAuthorizationModel(c, model), &parsed, nil,
	)
	if err != nil {
		return nil, err
	}
	if resolved == nil || resolved.Group == nil {
		return nil, service.ErrNoAvailableAccounts
	}
	requestKey := cloneAPIKeyWithGroup(apiKey, resolved.Group)
	c.Set(string(middleware2.ContextKeyAPIKey), requestKey)
	c.Set(tokenProGlobalGroupResolvedContextKey, true)
	// Downstream pricing/profit-control code reads the authenticated group from
	// ctxkey.Group, so keep the resolved group request-scoped as well. The
	// middleware's cached API key is never mutated.
	c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), ctxkey.Group, resolved.Group))
	if resolved.Subscription != nil {
		c.Set(string(middleware2.ContextKeySubscription), resolved.Subscription)
	}
	if err := service.BindTokenProImageTurn(c, requestKey); err != nil {
		return nil, err
	}
	return requestKey, nil
}

// nativeImageAuthorizationModel is the model the resolved text group must
// admit. Image routes stay in that group, and the allowlist checks the image
// model that will be forwarded, not the conversation model stored as a driver.
func nativeImageAuthorizationModel(_ *gin.Context, model string) string {
	return model
}

func tokenProGlobalTextRouteImageGeneration(c *gin.Context, key *service.APIKey) bool {
	if c == nil || c.Request == nil || c.Request.URL == nil || key == nil || !key.IsGlobal() {
		return false
	}
	if !strings.HasSuffix(c.Request.URL.Path, "/images/generations") {
		return false
	}
	driver := service.TokenProNativeImageDriver(c)
	return strings.HasPrefix(strings.ToLower(driver), "gpt-") && !service.IsGPTImageGenerationModel(driver)
}

func tokenProTextRouteGroup(c *gin.Context, key *service.APIKey, resolver *service.GatewayService) *service.Group {
	if key != nil && key.Group != nil && key.Group.ID > 0 {
		return key.Group
	}
	if c == nil || c.Request == nil {
		return nil
	}
	groupID, err := strconv.ParseInt(strings.TrimSpace(c.GetHeader(tokenProGroupIDHeader)), 10, 64)
	if err != nil || groupID <= 0 || resolver == nil {
		return nil
	}
	group, err := resolver.ResolveGroupByID(c.Request.Context(), groupID)
	if err != nil {
		return nil
	}
	return group
}

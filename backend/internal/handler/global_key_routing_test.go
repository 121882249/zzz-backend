//go:build unit

package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestResolveGlobalAPIKeyDoesNotTrustPersistedLegacyGroup(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	groupID := int64(16)
	key := &service.APIKey{
		ID: 1, UserID: 7, KeyType: service.APIKeyTypeGlobal,
		GroupID: &groupID, Group: &service.Group{ID: groupID},
	}

	_, err := resolveGlobalAPIKeyForModel(c, nil, key, 7, "gpt-5.6-sol")
	require.ErrorIs(t, err, service.ErrGlobalGroupRequired)
}

func TestResolveGlobalAPIKeyReusesOnlyRequestScopedResolution(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	groupID := int64(16)
	key := &service.APIKey{
		ID: 1, UserID: 7, KeyType: service.APIKeyTypeGlobal,
		GroupID: &groupID, Group: &service.Group{ID: groupID},
	}
	c.Set(tokenProGlobalGroupResolvedContextKey, true)

	resolved, err := resolveGlobalAPIKeyForModel(c, nil, key, 7, "gpt-5.6-sol")
	require.NoError(t, err)
	require.Same(t, key, resolved)
}

func TestResolveGlobalGeminiInteractionsRequiresGroup(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	h := &GatewayHandler{}
	router.POST("/v1beta/interactions", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{
			ID: 1, UserID: 7, KeyType: service.APIKeyTypeGlobal,
		})
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
		if h.ResolveGlobalKeyForRoute(c, "gemini-nano-banana-3") {
			c.Status(http.StatusNoContent)
		}
	})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1beta/interactions", nil))
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), `"code":400`)
	require.Contains(t, rec.Body.String(), `"reason":"group_id_required"`)
}

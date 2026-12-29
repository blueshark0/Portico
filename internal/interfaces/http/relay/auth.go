package relay

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// 占位 token 必须与写入各 CLI 配置的值一致。校验这个固定值无法区分本机用户。
const relayInboundToken = "portico"

func (s *Server) inboundAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if isAuthorizedInboundRequest(c.Request) {
			c.Next()
			return
		}
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
			"error": "unauthorized: expected the Portico placeholder token; re-enable the platform proxy in Portico to refresh the CLI config",
		})
	}
}

func isAuthorizedInboundRequest(r *http.Request) bool {
	candidates := []string{
		r.Header.Get("Authorization"),
		r.Header.Get("X-Api-Key"),
		r.Header.Get("X-Goog-Api-Key"),
		r.URL.Query().Get("key"),
	}
	for _, value := range candidates {
		if matchesInboundToken(value) {
			return true
		}
	}
	return false
}

func matchesInboundToken(value string) bool {
	normalized := strings.ToLower(strings.TrimSpace(value))
	normalized = strings.TrimSpace(strings.TrimPrefix(normalized, "bearer "))
	return normalized == relayInboundToken
}

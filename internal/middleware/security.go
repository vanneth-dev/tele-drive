package middleware

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"localdrive/internal/modules/auth"
)

func LoopbackSecurity(port int, authRepo *auth.Repository) gin.HandlerFunc {
	allowedHosts := map[string]bool{
		fmt.Sprintf("127.0.0.1:%d", port): true,
		fmt.Sprintf("localhost:%d", port): true,
	}
	if port == 0 {
		allowedHosts["127.0.0.1"] = true
		allowedHosts["localhost"] = true
	}

	return func(ctx *gin.Context) {
		host := strings.ToLower(ctx.Request.Host)
		if port > 0 {
			if !allowedHosts[host] {
				ctx.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "forbidden host header"})
				return
			}
		} else {
			baseHost := host
			if idx := strings.IndexByte(baseHost, ':'); idx >= 0 {
				baseHost = baseHost[:idx]
			}
			if baseHost != "127.0.0.1" && baseHost != "localhost" {
				ctx.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "forbidden host header"})
				return
			}
		}

		ctx.Header("X-Content-Type-Options", "nosniff")
		ctx.Header("X-Frame-Options", "DENY")
		ctx.Header("Referrer-Policy", "no-referrer")

		origin := ctx.GetHeader("Origin")
		if origin != "" {
			expected1 := "http://" + host
			if origin != expected1 {
				ctx.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "forbidden cross-origin request"})
				return
			}
		}

		ctx.Next()
	}
}

func RequireLocalAuth(authRepo *auth.Repository) gin.HandlerFunc {
	return func(ctx *gin.Context) {
		sessionCookie, _ := ctx.Cookie(auth.SessionCookieName)
		tokenHeader := ctx.GetHeader("X-Drive-Token")

		authedByCookie := authRepo.VerifySessionToken(sessionCookie)
		authedByHeader := authRepo.VerifyBootstrapToken(tokenHeader)

		if !authedByCookie && !authedByHeader {
			ctx.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "local authorization required"})
			return
		}

		if isStateChangingMethod(ctx.Request.Method) && !authedByHeader {
			csrfHeader := ctx.GetHeader("X-CSRF-Token")
			if !authRepo.VerifyCSRFToken(csrfHeader) {
				ctx.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "invalid or missing CSRF token"})
				return
			}
		}

		ctx.Next()
	}
}

func isStateChangingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

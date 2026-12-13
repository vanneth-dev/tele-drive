package auth

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

const (
	SessionCookieName = "teledrive_session"
	CSRFCookieName    = "teledrive_csrf"
)

type Controller struct {
	svc *Service
}

func NewController(svc *Service) *Controller {
	return &Controller{svc: svc}
}

func (c *Controller) Bootstrap(ctx *gin.Context) {
	token := ctx.Query("token")
	if token == "" {
		var req struct {
			Token string `json:"token"`
		}
		_ = ctx.ShouldBindJSON(&req)
		token = req.Token
	}
	if !c.svc.Repo().VerifyBootstrapToken(token) {
		ctx.JSON(http.StatusUnauthorized, gin.H{"error": "invalid local authorization token"})
		return
	}
	ctx.SetSameSite(http.SameSiteStrictMode)
	ctx.SetCookie(SessionCookieName, c.svc.Repo().SessionToken(), 86400*7, "/", "", false, true)
	ctx.SetCookie(CSRFCookieName, c.svc.Repo().CSRFToken(), 86400*7, "/", "", false, false)

	if ctx.Request.Method == http.MethodGet && ctx.Query("redirect") != "0" {
		ctx.Redirect(http.StatusFound, "/")
		return
	}
	ctx.JSON(http.StatusOK, c.svc.Status(true))
}

func (c *Controller) Status(ctx *gin.Context) {
	cookie, _ := ctx.Cookie(SessionCookieName)
	header := ctx.GetHeader("X-Drive-Token")
	authed := c.svc.Repo().VerifySessionToken(cookie) || c.svc.Repo().VerifyBootstrapToken(header)
	ctx.JSON(http.StatusOK, c.svc.Status(authed))
}

func (c *Controller) Connect(ctx *gin.Context) {
	var req struct {
		APIID   int    `json:"apiId"`
		APIHash string `json:"apiHash"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid credentials payload"})
		return
	}
	if err := c.svc.Connect(ctx.Request.Context(), req.APIID, req.APIHash); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, c.svc.Status(true))
}

func (c *Controller) LoginPhone(ctx *gin.Context) {
	var req struct {
		Phone string `json:"phone"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid phone payload"})
		return
	}
	if err := c.svc.LoginPhone(ctx.Request.Context(), req.Phone); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, c.svc.Status(true))
}

func (c *Controller) LoginCode(ctx *gin.Context) {
	var req struct {
		Code string `json:"code"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid code payload"})
		return
	}
	if err := c.svc.LoginCode(ctx.Request.Context(), req.Code); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, c.svc.Status(true))
}

func (c *Controller) LoginPassword(ctx *gin.Context) {
	var req struct {
		Password string `json:"password"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid password payload"})
		return
	}
	if err := c.svc.LoginPassword(ctx.Request.Context(), req.Password); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, c.svc.Status(true))
}

func (c *Controller) LoginQR(ctx *gin.Context) {
	if err := c.svc.LoginQR(ctx.Request.Context()); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, c.svc.Status(true))
}

func (c *Controller) ListChannels(ctx *gin.Context) {
	channels, err := c.svc.ListChannels(ctx.Request.Context())
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"channels": channels})
}

func (c *Controller) CreateChannel(ctx *gin.Context) {
	var req struct {
		Title string `json:"title"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	ch, d, err := c.svc.CreateChannel(ctx.Request.Context(), req.Title)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusCreated, gin.H{"channel": ch, "drive": d})
}

func (c *Controller) SelectChannel(ctx *gin.Context) {
	var req struct {
		ChannelID string `json:"channelId"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	ch, d, err := c.svc.SelectChannel(ctx.Request.Context(), req.ChannelID)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"channel": ch, "drive": d})
}

func (c *Controller) Disconnect(ctx *gin.Context) {
	err := c.svc.Disconnect(ctx.Request.Context())
	if err != nil {
		ctx.JSON(http.StatusOK, gin.H{
			"disconnected":   true,
			"revocationErr":  err.Error(),
			"manualSteps":    "Open Telegram -> Settings -> Devices and terminate the TeleDrive session manually.",
			"status":         c.svc.Status(true),
		})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{
		"disconnected": true,
		"status":       c.svc.Status(true),
	})
}

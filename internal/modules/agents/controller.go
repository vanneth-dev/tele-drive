package agents

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

type Controller struct {
	svc *Service
}

func NewController(svc *Service) *Controller {
	return &Controller{svc: svc}
}

func (c *Controller) ListCLIs(ctx *gin.Context) {
	ctx.JSON(http.StatusOK, gin.H{"clis": c.svc.DetectCLIs()})
}

func (c *Controller) ListTelegramGroups(ctx *gin.Context) {
	groups, err := c.svc.ListTelegramGroups(ctx.Request.Context())
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"groups": groups})
}

func (c *Controller) ListGroups(ctx *gin.Context) {
	groups, err := c.svc.ListGroups(ctx.Query("driveId"))
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if groups == nil {
		groups = []AccessGroup{}
	}
	ctx.JSON(http.StatusOK, gin.H{"groups": groups})
}

func (c *Controller) CreateGroup(ctx *gin.Context) {
	var req struct {
		DriveID            string   `json:"driveId"`
		Name               string   `json:"name"`
		SourceType         string   `json:"sourceType"`
		TelegramGroupID    string   `json:"telegramGroupId"`
		TelegramGroupTitle string   `json:"telegramGroupTitle"`
		Prefixes           []string `json:"prefixes"`
		FileFilter         string   `json:"fileFilter"`
		MaxFiles           int      `json:"maxFiles"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	g, err := c.svc.CreateGroup(req.DriveID, req.Name, req.SourceType, req.TelegramGroupID, req.TelegramGroupTitle, req.Prefixes, req.FileFilter, req.MaxFiles)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusCreated, gin.H{"group": g})
}

func (c *Controller) UpdateGroup(ctx *gin.Context) {
	var req struct {
		Name       string   `json:"name"`
		Prefixes   []string `json:"prefixes"`
		FileFilter string   `json:"fileFilter"`
		MaxFiles   int      `json:"maxFiles"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	g, err := c.svc.UpdateGroup(ctx.Param("id"), req.Name, req.Prefixes, req.FileFilter, req.MaxFiles)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"group": g})
}

func (c *Controller) DeleteGroup(ctx *gin.Context) {
	if err := c.svc.DeleteGroup(ctx.Param("id")); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"deleted": true})
}

func (c *Controller) ListMessages(ctx *gin.Context) {
	msgs, err := c.svc.ListMessages(ctx.Param("id"))
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if msgs == nil {
		msgs = []ChatMessage{}
	}
	ctx.JSON(http.StatusOK, gin.H{"messages": msgs})
}

func (c *Controller) ClearMessages(ctx *gin.Context) {
	if err := c.svc.ClearMessages(ctx.Param("id")); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"cleared": true})
}

func (c *Controller) Chat(ctx *gin.Context) {
	var req struct {
		AgentCLI string `json:"agentCli"`
		Prompt   string `json:"prompt"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	res, err := c.svc.Chat(ctx.Request.Context(), ctx.Param("id"), req.AgentCLI, req.Prompt)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, res)
}

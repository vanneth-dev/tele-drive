package backup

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

func (c *Controller) List(ctx *gin.Context) {
	folders, err := c.svc.List()
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if folders == nil {
		folders = []Folder{}
	}
	ctx.JSON(http.StatusOK, gin.H{"folders": folders})
}

func (c *Controller) Update(ctx *gin.Context) {
	var req struct {
		ScheduleIntervalSec int      `json:"scheduleIntervalSec"`
		Exclusions          []string `json:"exclusions"`
		Enabled             bool     `json:"enabled"`
		SyncMode            string   `json:"syncMode"`
		RemotePrefix        string   `json:"remotePrefix"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	folder, err := c.svc.UpdateConfig(ctx.Param("id"), req.ScheduleIntervalSec, req.Exclusions, req.Enabled, req.SyncMode, req.RemotePrefix)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"folder": folder})
}

func (c *Controller) Delete(ctx *gin.Context) {
	if err := c.svc.Remove(ctx.Param("id")); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"deleted": true})
}

func (c *Controller) SyncNow(ctx *gin.Context) {
	res, err := c.svc.SyncFolder(ctx.Request.Context(), ctx.Param("id"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"result": res})
}

func (c *Controller) RestoreVersion(ctx *gin.Context) {
	var req struct {
		FolderID    string `json:"folderId"`
		VersionID   string `json:"versionId"`
		Destination string `json:"destination"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	dest, err := c.svc.RestoreVersionToFolder(ctx.Request.Context(), req.FolderID, req.VersionID, req.Destination)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"restoredPath": dest})
}

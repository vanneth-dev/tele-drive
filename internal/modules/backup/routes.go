package backup

import "github.com/gin-gonic/gin"

func RegisterRoutes(rg *gin.RouterGroup, ctrl *Controller) {
	rg.GET("/backups/folders", ctrl.List)
	rg.PATCH("/backups/folders/:id", ctrl.Update)
	rg.DELETE("/backups/folders/:id", ctrl.Delete)
	rg.POST("/backups/folders/:id/sync", ctrl.SyncNow)
	rg.POST("/backups/restore", ctrl.RestoreVersion)
}

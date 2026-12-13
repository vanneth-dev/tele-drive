package files

import "github.com/gin-gonic/gin"

func RegisterRoutes(rg *gin.RouterGroup, ctrl *Controller) {
	rg.GET("/drives/:id/files", ctrl.List)
	rg.POST("/drives/:id/folders", ctrl.CreateFolder)
	rg.POST("/drives/:id/files/upload", ctrl.Upload)
	rg.GET("/drives/:id/files/:fileId/download", ctrl.Download)
	rg.GET("/drives/:id/files/:fileId/versions", ctrl.Versions)
	rg.PATCH("/drives/:id/files/:fileId/rename", ctrl.Rename)
	rg.POST("/drives/:id/files/:fileId/trash", ctrl.Trash)
	rg.POST("/drives/:id/files/:fileId/restore", ctrl.Restore)
	rg.DELETE("/drives/:id/files/:fileId", ctrl.PermanentDelete)
}

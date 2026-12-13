package drive

import "github.com/gin-gonic/gin"

func RegisterRoutes(rg *gin.RouterGroup, ctrl *Controller) {
	rg.GET("/drives", ctrl.List)
	rg.POST("/drives", ctrl.Create)
	rg.POST("/drives/:id/encryption/enable", ctrl.EnableEncryption)
	rg.POST("/drives/:id/encryption/recover", ctrl.RecoverEncryption)
	rg.POST("/drives/:id/rebuild", ctrl.Rebuild)
}

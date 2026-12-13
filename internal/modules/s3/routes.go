package s3

import "github.com/gin-gonic/gin"

func RegisterAdminRoutes(rg *gin.RouterGroup, ctrl *Controller) {
	rg.GET("/s3/status", ctrl.AdminStatus)
	rg.POST("/s3/toggle", ctrl.AdminToggle)
	rg.GET("/s3/keys", ctrl.AdminListKeys)
	rg.POST("/s3/keys", ctrl.AdminCreateKey)
	rg.DELETE("/s3/keys/:id", ctrl.AdminRevokeKey)
}

func RegisterS3GatewayRoutes(r *gin.Engine, ctrl *Controller) {
	r.GET("/", ctrl.ListBuckets)
	r.PUT("/:bucket", ctrl.HandleBucket)
	r.HEAD("/:bucket", ctrl.HandleBucket)
	r.GET("/:bucket", ctrl.HandleBucket)
	r.Any("/:bucket/*key", ctrl.HandleObject)
}

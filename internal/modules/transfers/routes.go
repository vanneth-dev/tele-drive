package transfers

import "github.com/gin-gonic/gin"

func RegisterRoutes(rg *gin.RouterGroup, ctrl *Controller) {
	rg.GET("/transfers", ctrl.List)
	rg.GET("/transfers/events", ctrl.Stream)
}

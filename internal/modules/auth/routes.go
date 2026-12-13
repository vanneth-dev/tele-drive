package auth

import "github.com/gin-gonic/gin"

func RegisterPublicRoutes(rg *gin.RouterGroup, ctrl *Controller) {
	rg.GET("/auth/bootstrap", ctrl.Bootstrap)
	rg.POST("/auth/bootstrap", ctrl.Bootstrap)
	rg.GET("/auth/status", ctrl.Status)
}

func RegisterProtectedRoutes(rg *gin.RouterGroup, ctrl *Controller) {
	rg.POST("/auth/connect", ctrl.Connect)
	rg.POST("/auth/login/phone", ctrl.LoginPhone)
	rg.POST("/auth/login/code", ctrl.LoginCode)
	rg.POST("/auth/login/password", ctrl.LoginPassword)
	rg.POST("/auth/login/qr", ctrl.LoginQR)
	rg.GET("/auth/channels", ctrl.ListChannels)
	rg.POST("/auth/channels/create", ctrl.CreateChannel)
	rg.POST("/auth/channels/select", ctrl.SelectChannel)
	rg.POST("/auth/disconnect", ctrl.Disconnect)
}

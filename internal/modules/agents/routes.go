package agents

import "github.com/gin-gonic/gin"

func RegisterRoutes(rg *gin.RouterGroup, c *Controller) {
	rg.GET("/agents/clis", c.ListCLIs)
	rg.GET("/agents/telegram-groups", c.ListTelegramGroups)
	rg.GET("/agents/groups", c.ListGroups)
	rg.POST("/agents/groups", c.CreateGroup)
	rg.PATCH("/agents/groups/:id", c.UpdateGroup)
	rg.DELETE("/agents/groups/:id", c.DeleteGroup)
	rg.GET("/agents/groups/:id/messages", c.ListMessages)
	rg.DELETE("/agents/groups/:id/messages", c.ClearMessages)
	rg.POST("/agents/groups/:id/chat", c.Chat)
}

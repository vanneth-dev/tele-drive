package transfers

import (
	"encoding/json"
	"io"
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
	ctx.JSON(http.StatusOK, gin.H{"transfers": c.svc.List()})
}

func (c *Controller) Stream(ctx *gin.Context) {
	ch, unsub := c.svc.Subscribe()
	defer unsub()

	ctx.Header("Content-Type", "text/event-stream")
	ctx.Header("Cache-Control", "no-cache")
	ctx.Header("Connection", "keep-alive")

	initial, _ := json.Marshal(c.svc.List())
	ctx.SSEvent("snapshot", string(initial))
	ctx.Writer.Flush()

	ctx.Stream(func(w io.Writer) bool {
		select {
		case <-ctx.Request.Context().Done():
			return false
		case ev, ok := <-ch:
			if !ok {
				return false
			}
			b, _ := json.Marshal(ev)
			ctx.SSEvent("transfer", string(b))
			return true
		}
	})
}

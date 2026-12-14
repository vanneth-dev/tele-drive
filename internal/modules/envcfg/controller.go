package envcfg

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"localdrive/internal/envconfig"
)

type Controller struct {
	dataDir string
}

func NewController(dataDir string) *Controller {
	return &Controller{dataDir: dataDir}
}

func RegisterRoutes(rg *gin.RouterGroup, c *Controller) {
	rg.GET("/settings/env", c.getEnv)
	rg.PUT("/settings/env", c.putEnv)
}

func (c *Controller) getEnv(ctx *gin.Context) {
	st, err := envconfig.Read(c.dataDir)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{
		"path":            st.Path,
		"exists":          st.Exists,
		"raw":             st.Raw,
		"settings":        st.Settings,
		"restartRequired": false,
	})
}

type updateEnvRequest struct {
	Mode     string              `json:"mode"`
	Settings *envconfig.Settings `json:"settings,omitempty"`
	Raw      string              `json:"raw,omitempty"`
}

func (c *Controller) putEnv(ctx *gin.Context) {
	var req updateEnvRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}

	var (
		st  envconfig.FileState
		err error
	)
	switch req.Mode {
	case "raw":
		st, err = envconfig.SaveRaw(c.dataDir, req.Raw)
	case "", "structured":
		if req.Settings == nil {
			ctx.JSON(http.StatusBadRequest, gin.H{"error": "settings payload is required"})
			return
		}
		st, err = envconfig.SaveStructured(c.dataDir, *req.Settings)
	default:
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "mode must be 'structured' or 'raw'"})
		return
	}
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	ctx.JSON(http.StatusOK, gin.H{
		"path":            st.Path,
		"exists":          st.Exists,
		"raw":             st.Raw,
		"settings":        st.Settings,
		"restartRequired": true,
	})
}

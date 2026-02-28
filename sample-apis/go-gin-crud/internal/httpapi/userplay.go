package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

type ActionRequest struct {
	Target string            `json:"target" binding:"required"`
	Meta   map[string]string `json:"meta"`
}

type ActionResponse struct {
	OK      bool   `json:"ok"`
	Action  string `json:"action"`
	TraceID string `json:"traceId"`
}

func registerUserPlayRoutes(g *gin.RouterGroup) {
	userPlay := g.Group("/userplay")

	userPlay.POST("/sender-payment", func(c *gin.Context) {
		var req ActionRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"ok": false, "error": "invalid body"})
			return
		}
		c.JSON(http.StatusOK, ActionResponse{OK: true, Action: "send", TraceID: "trace-send-001"})
	})

	userPlay.POST("/trigger", func(c *gin.Context) {
		c.JSON(http.StatusOK, ActionResponse{OK: true, Action: "trigger", TraceID: "trace-trigger-001"})
	})

	manual := userPlay.Group("/manual")
	manual.POST("/trigger", func(c *gin.Context) {
		c.JSON(http.StatusOK, ActionResponse{OK: true, Action: "manual-trigger", TraceID: "trace-manual-trigger-001"})
	})
	manual.POST("/sign", func(c *gin.Context) {
		c.JSON(http.StatusOK, ActionResponse{OK: true, Action: "manual-sign", TraceID: "trace-manual-sign-001"})
	})

	callback := manual.Group("/trigger")
	callback.POST("/callback", func(c *gin.Context) {
		c.JSON(http.StatusOK, ActionResponse{OK: true, Action: "manual-trigger-callback", TraceID: "trace-manual-callback-001"})
	})
}

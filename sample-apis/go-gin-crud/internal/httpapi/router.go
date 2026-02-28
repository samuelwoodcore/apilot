package httpapi

import (
	"github.com/gin-gonic/gin"
)

func NewRouter() *gin.Engine {
	r := gin.Default()

	v1 := r.Group("/v1")
	registerUserRoutes(v1)
	registerUserPlayRoutes(v1)

	return r
}

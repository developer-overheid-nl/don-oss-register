package main

import (
	"io"

	"github.com/gin-gonic/gin"
)

// In productie draait gin in release mode (GIN_MODE=release in de
// Dockerfile) en schrijft gin zelf niets naar stdout; de tests ook.
func init() {
	gin.SetMode(gin.ReleaseMode)
	gin.DefaultWriter = io.Discard
	gin.DefaultErrorWriter = io.Discard
}

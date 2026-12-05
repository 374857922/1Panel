//go:build !linux || xpack || enterprise

package helper

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

func (m *multiNodeHelper) proxyFleetNode(c *gin.Context, _ string) {
	c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
		"code":    http.StatusForbidden,
		"message": "remote Fleet access is unavailable in this build",
	})
}

func checkFleetBackupUsed(string) error { return nil }

package adminapi

import "github.com/gin-gonic/gin"

func (a API) certificateInventory(c *gin.Context) {
	n, yes := limit(c)
	if !yes {
		return
	}
	page, err := a.Store.CertificateInventory(c.Request.Context(), c.Query("status"), c.Query("after"), n)
	result(c, page, err)
}

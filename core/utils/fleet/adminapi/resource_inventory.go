package adminapi

import "github.com/gin-gonic/gin"

func(a API)resourceInventory(c *gin.Context){
	n,yes:=limit(c);if !yes{return}
	items,err:=a.Store.ResourceInventory(c.Request.Context(),c.Query("after"),c.Query("group"),n)
	result(c,items,err)
}

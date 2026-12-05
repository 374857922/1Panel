package adminapi

import (
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

func(a API)metrics(c *gin.Context){
	from,err:=parseMetricTime(c.Query("from"));if err!=nil{fail(c,http.StatusBadRequest,"FLEET_INVALID_INPUT");return}
	to,err:=parseMetricTime(c.Query("to"));if err!=nil{fail(c,http.StatusBadRequest,"FLEET_INVALID_INPUT");return}
	limit:=500
	if raw:=c.Query("limit");raw!=""{var n int;if _,err:=fmt.Sscanf(raw,"%d",&n);err!=nil||n<1||n>1000{fail(c,400,"FLEET_INVALID_INPUT");return};limit=n}
	items,err:=a.Store.Metrics(c.Request.Context(),c.Param("id"),from,to,limit)
	result(c,items,err)
}
func parseMetricTime(raw string)(time.Time,error){if raw==""{return time.Time{},nil};return time.Parse(time.RFC3339Nano,raw)}

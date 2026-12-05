//go:build linux && !xpack && !enterprise

package router

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/1Panel-dev/1Panel/core/constant"
	"github.com/1Panel-dev/1Panel/core/global"
	"github.com/1Panel-dev/1Panel/core/init/session/psession"
	"github.com/gin-gonic/gin"
)

func TestFleetAdminSessionBoundary(t *testing.T){
	old:=global.SESSION
	oldDemo:=global.CONF.Base.IsDemo
	global.SESSION=psession.NewPSession("")
	global.CONF.Base.IsDemo=false
	t.Cleanup(func(){global.SESSION=old;global.CONF.Base.IsDemo=oldDemo})
	makeCookies:=func(id string)[]*http.Cookie{
		t.Helper()
		w:=httptest.NewRecorder()
		c,_:=gin.CreateTestContext(w)
		c.Request=httptest.NewRequest("GET","https://panel.invalid/",nil)
		if err:=global.SESSION.Set(c,psession.SessionUser{ID:id,Name:"tester"},true,600);err!=nil{t.Fatal(err)}
		return w.Result().Cookies()
	}
	admin:=makeCookies(psession.SuperAdminSessionUserID)
	ordinary:=makeCookies("other-user")
	for _,tc:=range []struct{
		name,method string
		cookies []*http.Cookie
		csrf bool
		flag,header string
		allowed bool
	}{
		{"anonymous","GET",nil,false,"","",false},
		{"ordinary","GET",ordinary,false,"","",false},
		{"admin read","GET",admin,false,"","",true},
		{"missing csrf","POST",admin,false,"","",false},
		{"admin write","POST",admin,true,"","",true},
		{"api key","GET",admin,false,"API_AUTH","",false},
		{"local bypass","GET",admin,false,"LOCAL_REQUEST","",false},
		{"mcp","GET",admin,false,"MCP_API_AUTH","",false},
		{"bearer","GET",admin,false,"","Authorization",false},
		{"api credential","GET",admin,false,"","1Panel-Token",false},
	}{
		t.Run(tc.name,func(t *testing.T){
			c,_:=gin.CreateTestContext(httptest.NewRecorder())
			c.Request=httptest.NewRequest(tc.method,"https://panel.invalid/api/v2/core/fleet/nodes",nil)
			for _,cookie:=range tc.cookies{
				c.Request.AddCookie(cookie)
				if tc.csrf&&cookie.Name==constant.CSRFTokenName{c.Request.Header.Set(constant.CSRFHeaderName,cookie.Value)}
			}
			if tc.flag!=""{c.Set(tc.flag,true)}
			if tc.header!=""{c.Request.Header.Set(tc.header,"untrusted")}
			_,err:=fleetAdmin(c)
			if (err==nil)!=tc.allowed{t.Fatalf("expected allowed=%v, got %v",tc.allowed,err)}
		})
	}
}

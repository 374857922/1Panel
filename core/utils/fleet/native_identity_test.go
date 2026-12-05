package fleet

import (
	"net/http/httptest"
	"testing"
)

func TestNativeRequestIdentity(t *testing.T) {
	for _,tc:=range []struct{query string;headers []string;want string;ok bool}{
		{"",nil,"",true},
		{"?fleetNodeId=a",nil,"a",true},
		{"",[]string{"a"},"a",true},
		{"?fleetNodeId=a",[]string{"a"},"a",true},
		{"?fleetNodeId=b",[]string{"a"},"",false},
		{"?fleetNodeId=a&fleetNodeId=a",nil,"",false},
		{"",[]string{"a","a"},"",false},
		{"?fleetNodeId=",nil,"",false},
		{"?operateNode=edge&operateNode=other",nil,"",false},
	}{
		r:=httptest.NewRequest("GET","/api/v2/files/search"+tc.query,nil)
		for _,h:=range tc.headers{r.Header.Add("X-Fleet-Node-ID",h)}
		got,ok:=NativeRequestIdentity(r)
		if got!=tc.want||ok!=tc.ok{t.Fatalf("%+v got %q %v",tc,got,ok)}
	}
}

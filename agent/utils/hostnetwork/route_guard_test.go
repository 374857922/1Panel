package hostnetwork
import(
	"os"
	"path/filepath"
	"testing"
)
func TestDurableRouteFileConflict(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config")
	f:=routeGuardFile{Path:path,Before:[]byte("old"),After:[]byte("new"),Mode:0600}
	for _,content:=range []string{"old","new","external"}{
		if err:=os.WriteFile(path,[]byte(content),0600);err!=nil{t.Fatal(err)}
		_,err:=checkRouteFile(f)
		if (err!=nil)!=(content=="external"){t.Fatalf("%s: %v",content,err)}
	}
	if err:=os.Remove(path);err!=nil{t.Fatal(err)}
	target:=filepath.Join(filepath.Dir(path),"target")
	if err:=os.WriteFile(target,[]byte("old"),0600);err!=nil{t.Fatal(err)}
	if err:=os.Symlink(target,path);err!=nil{t.Fatal(err)}
	if _,err:=checkRouteFile(f);err==nil{t.Fatal("symlink accepted")}
}
func TestDurableRouteIdentity(t *testing.T){
	r:=Route{Interface:"eth0",Table:"main",Family:"IPv4",Destination:"192.0.2.0/24",Metric:100,Protocol:"static"}
	if n,e:=guardRouteCount(r,[]Route{r});e!=nil||n!=1{t.Fatal(n,e)}
	other:=r;other.Protocol="dhcp"
	if _,e:=guardRouteCount(r,[]Route{other});e==nil{t.Fatal("DHCP route accepted")}
	if _,e:=guardRouteCount(r,[]Route{r,r});e==nil{t.Fatal("ambiguous route accepted")}
	if allowedRouteConfig("ifupdown","/etc/network/../passwd"){t.Fatal("path traversal")}
}

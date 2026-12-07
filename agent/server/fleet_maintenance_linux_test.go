//go:build linux && !xpack && !enterprise

package server
import(
 "context"
 "net"
 "net/http"
 "net/http/httptest"
 "os"
 "path/filepath"
 "syscall"
 "strconv"
 "testing"
)
func TestNativeMaintenanceAdmission(t *testing.T){
 if os.Geteuid()!=0{t.Skip("root ownership boundary")}
 root:=t.TempDir();jobs:=filepath.Join(root,"jobs")
 if e:=os.Mkdir(jobs,0700);e!=nil{t.Fatal(e)}
 cfg:=filepath.Join(root,"config.json")
 if release,e:=nativeReadAdmission(cfg);e!=nil{t.Fatal(e)}else{release()}
 if e:=os.WriteFile(cfg,[]byte("{\"role\":\"agent\",\"jobDir\":"+strconv.Quote(jobs)+"}"),0600);e!=nil{t.Fatal(e)}
 release,e:=nativeReadAdmission(cfg);if e!=nil{t.Fatal(e)}
 f,e:=os.Open(jobs);if e!=nil{t.Fatal(e)};defer f.Close()
 if e=syscall.Flock(int(f.Fd()),syscall.LOCK_EX|syscall.LOCK_NB);e==nil{t.Fatal("maintenance entered during native work")}
 release()
 if e=syscall.Flock(int(f.Fd()),syscall.LOCK_EX|syscall.LOCK_NB);e!=nil{t.Fatal(e)}
 if release,e=nativeReadAdmission(cfg);e==nil{release();t.Fatal("native work entered maintenance")}
 if e=syscall.Flock(int(f.Fd()),syscall.LOCK_UN);e!=nil{t.Fatal(e)}
 id:="01234567-89ab-4def-8123-456789abcdef"
 job:=filepath.Join(jobs,id+".json")
 if e=os.WriteFile(job,[]byte("{\"id\":\""+id+"\",\"state\":\"unknown\"}"),0600);e!=nil{t.Fatal(e)}
 if release,e=nativeReadAdmission(cfg);e==nil{release();t.Fatal("unknown allowed")}
 if e=os.WriteFile(job,[]byte("{\"id\":\""+id+"\",\"state\":\"confirmed\"}"),0600);e!=nil{t.Fatal(e)}
 if release,e=nativeReadAdmission(cfg);e!=nil{t.Fatal(e)}else{release()}
}
func TestNativeReadinessLocalOnly(t *testing.T){
 r:=httptest.NewRequest(http.MethodPost,"/api/v2/settings/search",nil)
 if nativeReadiness(r){t.Fatal("non Unix readiness bypass")}
 r=r.WithContext(context.WithValue(r.Context(),http.LocalAddrContextKey,&net.UnixAddr{Name:"/etc/1panel/agent.sock",Net:"unix"}))
 if !nativeReadiness(r){t.Fatal("local readiness blocked")}
 r.URL.Path="/api/v2/settings/update"
 if nativeReadiness(r){t.Fatal("write bypass")}
}

//go:build linux && !xpack && !enterprise

package server

import(
 "encoding/json"
 "errors"
 "io"
 "net"
 "net/http"
 "os"
 "path/filepath"
 "regexp"
 "strings"
 "syscall"
)
const nativeUpdaterConfig="/etc/1panel/fleet-updater.json"
var nativeJobName=regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\\.json$")
var errNativeMaintenance=errors.New("Fleet maintenance pending")
func nativeProtectedFile(path string)(*os.File,error){
 fd,e:=syscall.Open(path,syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC,0);if e!=nil{return nil,e}
 f:=os.NewFile(uintptr(fd),path)
 st,e:=f.Stat()
 if e!=nil||!st.Mode().IsRegular()||st.Mode().Perm()!=0600||st.Sys().(*syscall.Stat_t).Uid!=0||st.Size()>65536{f.Close();return nil,errNativeMaintenance}
 return f,nil
}
func nativeProtectedJSON(path string,out any)error{
 f,e:=nativeProtectedFile(path);if e!=nil{return e};defer f.Close()
 b,e:=io.ReadAll(io.LimitReader(f,65537));if e!=nil||len(b)>65536{return errNativeMaintenance}
 return json.Unmarshal(b,out)
}
func nativeReadAdmission(config string)(func(),error){
 var cfg struct{JobDir string `json:"jobDir"`;Role string `json:"role"`}
 e:=nativeProtectedJSON(config,&cfg)
 if os.IsNotExist(e){return func(){},nil} // Updater not provisioned.
 if e!=nil||(cfg.Role!="core"&&cfg.Role!="agent")||!filepath.IsAbs(cfg.JobDir)||filepath.Clean(cfg.JobDir)!=cfg.JobDir{return nil,errNativeMaintenance}
 resolved,e:=filepath.EvalSymlinks(cfg.JobDir);if e!=nil||resolved!=cfg.JobDir{return nil,errNativeMaintenance}
 fd,e:=syscall.Open(cfg.JobDir,syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC,0);if e!=nil{return nil,e}
 f:=os.NewFile(uintptr(fd),cfg.JobDir)
 release:=func(){f.Close()}
 st,e:=f.Stat();if e!=nil||st.Mode().Perm()!=0700||st.Sys().(*syscall.Stat_t).Uid!=0{release();return nil,errNativeMaintenance}
 if e=syscall.Flock(fd,syscall.LOCK_SH|syscall.LOCK_NB);e!=nil{release();return nil,e}
 rows,e:=f.ReadDir(-1);if e!=nil{release();return nil,e}
 count:=0
 for _,row:=range rows{
  if !strings.HasSuffix(row.Name(),".json"){continue}
  count++
  if count>128||!nativeJobName.MatchString(row.Name()){release();return nil,errNativeMaintenance}
  var job struct{ID string `json:"id"`;State string `json:"state"`}
  if e=nativeProtectedJSON(filepath.Join(cfg.JobDir,row.Name()),&job);e!=nil||job.ID+".json"!=row.Name()||(job.State!="confirmed"&&job.State!="rolled_back"&&job.State!="rejected"){release();return nil,errNativeMaintenance}
 }
 return release,nil
}
func nativeReadiness(r *http.Request)bool{
 if r.URL.RawQuery!=""||r.URL.RawPath!=""||r.Header.Get("Upgrade")!=""{return false}
 // The runner needs this exact native readiness call while it owns the
 // exclusive lock. It already uses the root-only local Unix socket.
 addr,ok:=r.Context().Value(http.LocalAddrContextKey).(net.Addr)
 if !ok||addr.Network()!="unix"{return false}
 return (r.Method==http.MethodPost&&r.URL.Path=="/api/v2/settings/search")||(r.Method==http.MethodGet&&r.URL.Path=="/api/v2/health/check")
}
func wrapNativeMaintenance(next http.Handler)http.Handler{
 return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  if nativeReadiness(r){next.ServeHTTP(w,r);return}
  release,e:=nativeReadAdmission(nativeUpdaterConfig)
  if e!=nil{
   w.Header().Set("Content-Type","application/json");w.Header().Set("Cache-Control","no-store")
   w.WriteHeader(http.StatusServiceUnavailable);_,_=w.Write([]byte("{\"code\":503,\"message\":\"FLEET_MAINTENANCE_PENDING\"}"));return
  }
  defer release();next.ServeHTTP(w,r)
 })
}

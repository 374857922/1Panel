//go:build linux

package fleet

import (
 "context"
 "os"
 "path/filepath"
 "strings"
 "sort"

 "golang.org/x/sys/unix"
)
const maxRetiredReleases=256
type retiredRelease struct{ Manifest []byte }
func(c ReleaseCache) checkRetiredRelease(m ReleaseManifest)error{
 entries,e:=os.ReadDir(c.Dir);if e!=nil{return e}
 n:=0
 for _,entry:=range entries{
  if !strings.HasPrefix(entry.Name(),".retired-"){continue}
  id:=strings.TrimPrefix(entry.Name(),".retired-")
  if !validLeaseHex(id){return ErrReleaseInvalid}
  n++;if n>maxRetiredReleases{return ErrReleaseInvalid}
  var r retiredRelease
  if e=readFleetJSON(c.Dir,entry.Name(),&r);e!=nil{return e}
  old,e:=VerifyReleaseManifest(r.Manifest,c.PublicKey);if e!=nil||old.SHA256!=id{return ErrReleaseInvalid}
  if (old.Version==m.Version||old.SHA256==m.SHA256)&&(old.SHA256!=m.SHA256||old.Version!=m.Version||old.Revision!=m.Revision||old.Size!=m.Size){return ErrReleaseInvalid}
 }
 return nil
}
// Retention is deliberately conservative: keep current and all newer
// releases, the two newest cached releases, and every unresolved reference.
type ReleaseRetentionRow struct{
 Manifest ReleaseManifest `json:"manifest"`
 Protected bool `json:"protected"`
 Reason string `json:"reason"`
}
func(c ReleaseCache) RetentionPlan(current string,refs map[string]bool)([]ReleaseRetentionRow,error){
 if !ValidReleaseTag(current){return nil,ErrReleaseInvalid}
 rows,e:=c.List();if e!=nil{return nil,e}
 sort.Slice(rows,func(i,j int)bool{n,_:=CompareReleaseTags(rows[i].Version,rows[j].Version);return n>0})
 out:=make([]ReleaseRetentionRow,0,len(rows))
 for i,m:=range rows{
  n,e:=CompareReleaseTags(m.Version,current);if e!=nil{return nil,e}
  reason:=""
  switch{case refs[m.SHA256]:reason="task_reference";case n>=0:reason="current_or_newer";case i<2:reason="recent_release"}
  out=append(out,ReleaseRetentionRow{m,reason!="",reason})
 }
 return out,nil
}
// Caller must hold exclusive maintenance admission and the job-directory
// lock, and provide a fresh scheduler reference snapshot. The cache lock
// serializes imports/finalization. Keep signed version tombstones forever
// (bounded, no automatic eviction) so deleting bytes cannot enable equivocation.
func(c ReleaseCache) Retire(ctx context.Context,id,current string,refs map[string]bool)error{
 if !validLeaseHex(id)||c.check()!=nil{return ErrReleaseInvalid}
 lock,e:=releaseLock(c.Dir);if e!=nil{return e};defer lock.Close()
 plan,e:=c.RetentionPlan(current,refs);if e!=nil{return e}
 allowed:=false;for _,r:=range plan{if r.Manifest.SHA256==id&&!r.Protected{allowed=true}}
 if !allowed{return ErrReleaseInvalid}
 m,raw,f,e:=c.OpenVerifiedBundle(ctx,id);if e!=nil{return e};f.Close()
 if e=c.checkRetiredRelease(m);e!=nil{return e}
 dir:=filepath.Join(c.Dir,id)
 entries,e:=os.ReadDir(dir);if e!=nil||len(entries)!=2{return ErrReleaseInvalid}
 for _,entry:=range entries{
  if entry.Name()!=m.Archive&&entry.Name()!=ReleaseManifestName{return ErrReleaseInvalid}
  if !entry.Type().IsRegular(){return ErrReleaseInvalid}
 }
 tomb:=".retired-"+id
 var prior retiredRelease
 if e=readFleetJSON(c.Dir,tomb,&prior);os.IsNotExist(e){
  all,e:=os.ReadDir(c.Dir);if e!=nil{return e}
  count:=0;for _,entry:=range all{if strings.HasPrefix(entry.Name(),".retired-"){count++}}
  if count>=maxRetiredReleases{return ErrReleaseInvalid}
  if e=writeFleetJSON(c.Dir,tomb,retiredRelease{raw});e!=nil{return e}
 }else if e!=nil{return e}
 // No recursive removal of arbitrary directories. Interrupted deletion
 // leaves a quarantine for explicit root inspection, not an installable cache.
 quarantine:=filepath.Join(c.Dir,".evict-"+id)
 if ctx.Err()!=nil{return ctx.Err()}
 if e=unix.Renameat2(unix.AT_FDCWD,dir,unix.AT_FDCWD,quarantine,unix.RENAME_NOREPLACE);e!=nil{return e}
 if e=syncReleaseDir(c.Dir);e!=nil{return e}
 if e=os.Remove(filepath.Join(quarantine,m.Archive));e!=nil{return e}
 if e=os.Remove(filepath.Join(quarantine,ReleaseManifestName));e!=nil{return e}
 if e=os.Remove(quarantine);e!=nil{return e}
 return syncReleaseDir(c.Dir)
}

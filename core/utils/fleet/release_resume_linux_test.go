//go:build linux

package fleet

import(
 "bytes"
 "context"
 "crypto/sha256"
 "encoding/hex"
 "testing"
)
func TestReleaseResumeDurability(t *testing.T){
 raw,archive,m,pub:=fixtureUniversalRelease(t,"")
 ctx:=context.Background()
 cache:=ReleaseCache{Dir:releaseTestDirectory(t),PublicKey:pub}
 s,e:=cache.BeginResume(ctx,raw);if e!=nil||s.Offset!=0||s.Complete{t.Fatal(s,e)}
 if _,e=cache.FinishResume(ctx,m.SHA256);e==nil{t.Fatal("incomplete archive published")}
 if _,e=cache.PutResumeChunk(ctx,m.SHA256,0,m.SHA256,bytes.NewReader([]byte("bad")));e==nil{t.Fatal("bad chunk accepted")}
 for offset:=int64(0);offset<m.Size;{
  n:=chunkLength(m,offset);data:=archive[offset:offset+n]
  sum:=sha256.Sum256(data);hash:=hex.EncodeToString(sum[:])
  s,e=cache.PutResumeChunk(ctx,m.SHA256,offset,hash,bytes.NewReader(data));if e!=nil||s.Offset!=offset+n{t.Fatal(s,e)}
  cache=ReleaseCache{Dir:cache.Dir,PublicKey:pub}
  again,e:=cache.BeginResume(ctx,raw);if e!=nil||again.Offset!=s.Offset{t.Fatal("lost checkpoint",again,e)}
  if _,e=cache.PutResumeChunk(ctx,m.SHA256,offset,hash,bytes.NewReader(data));e!=nil{t.Fatal("idempotent retry",e)}
  offset+=n
 }
 if rows,e:=cache.List();e!=nil||len(rows)!=0{t.Fatal("partial visible as installed",e)}
 s,e=cache.FinishResume(ctx,m.SHA256);if e!=nil||!s.Complete{t.Fatal("final verification",s,e)}
 s,e=cache.BeginResume(ctx,raw);if e!=nil||!s.Complete{t.Fatal("lost completion response",s,e)}
}

func TestDiscardResumePreservesVerifiedRelease(t *testing.T){
 raw,archive,m,pub:=fixtureUniversalRelease(t,"")
 ctx:=context.Background()
 c:=ReleaseCache{Dir:releaseTestDirectory(t),PublicKey:pub}
 if _,e:=c.BeginResume(ctx,raw);e!=nil{t.Fatal(e)}
 if _,e:=c.Import(ctx,raw,bytes.NewReader(archive));e!=nil{t.Fatal(e)}
 if e:=c.DiscardResume(m.SHA256);e!=nil{t.Fatal(e)}
 if _,_,f,e:=c.OpenVerifiedBundle(ctx,m.SHA256);e!=nil{t.Fatal(e)}else{f.Close()}
}

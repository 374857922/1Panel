//go:build linux

package fleet

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCAStorage(t *testing.T){
	dir:=t.TempDir()
	if err:=os.Chmod(dir,0700);err!=nil{t.Fatal(err)}
	now:=time.Now().UTC().Truncate(time.Second)
	ca,err:=NewCertificateAuthority(testControlPlaneID,now,5*365*24*time.Hour)
	if err!=nil{t.Fatal(err)}
	if err:=SaveNewCA(dir,ca);err!=nil{t.Fatal(err)}
	got,err:=LoadStoredCA(dir,testControlPlaneID,now)
	if err!=nil||!bytes.Equal(got.CertificatePEM(),ca.CertificatePEM()){t.Fatalf("load: %v",err)}
	if err:=SaveNewCA(dir,ca);err==nil{t.Fatal("overwrote CA")}
	if _,err:=LoadStoredCA(dir,testOtherNodeID,now);err==nil{t.Fatal("wrong CA identity")}
	path:=filepath.Join(dir,"ca.pem")
	if err:=os.Chmod(path,0644);err!=nil{t.Fatal(err)}
	if _,err:=LoadStoredCA(dir,testControlPlaneID,now);err==nil{t.Fatal("insecure permissions accepted")}
	if err:=os.Rename(path,path+".old");err!=nil{t.Fatal(err)}
	if err:=os.Symlink(path+".old",path);err!=nil{t.Fatal(err)}
	if _,err:=LoadStoredCA(dir,testControlPlaneID,now);err==nil{t.Fatal("symlink accepted")}
}

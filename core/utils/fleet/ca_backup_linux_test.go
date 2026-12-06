//go:build linux

package fleet

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEncryptedCABackup(t *testing.T){
	now:=time.Now().UTC().Truncate(time.Second)
	src,dst,backupDir:=t.TempDir(),t.TempDir(),t.TempDir()
	for _,d:=range []string{src,dst,backupDir}{if err:=os.Chmod(d,0700);err!=nil{t.Fatal(err)}}
	ca,err:=NewCertificateAuthority(testControlPlaneID,now,5*365*24*time.Hour)
	if err!=nil{t.Fatal(err)}
	if err=SaveNewCA(src,ca);err!=nil{t.Fatal(err)}
	fp,err:=CertificateFingerprint(ca.CertificatePEM())
	if err!=nil{t.Fatal(err)}
	pass:=[]byte("test-only-long-passphrase")
	data,err:=EncryptStoredCABackup(src,testControlPlaneID,pass,now)
	if err!=nil{t.Fatal(err)}
	if bytes.Contains(data,[]byte("PRIVATE KEY")){t.Fatal("plaintext key in backup")}
	path:=filepath.Join(backupDir,"ca.fleetbak")
	if err=SaveCABackupFile(path,data);err!=nil{t.Fatal(err)}
	if err=SaveCABackupFile(path,data);err==nil{t.Fatal("backup overwritten")}
	data,err=ReadCABackupFile(path)
	if err!=nil{t.Fatal(err)}
	if err=VerifyCABackup(data,testControlPlaneID,fp,pass,now);err!=nil{t.Fatal(err)}
	if err=VerifyCABackup(data,testControlPlaneID,fp,[]byte("wrong-long-passphrase"),now);err==nil{t.Fatal("wrong passphrase accepted")}
	if err=VerifyCABackup(data,testOtherNodeID,fp,pass,now);err==nil{t.Fatal("wrong identity accepted")}
	tampered:=append([]byte(nil),data...)
	tampered[len(tampered)-1]^=1
	if err=VerifyCABackup(tampered,testControlPlaneID,fp,pass,now);err==nil{t.Fatal("tampered backup accepted")}
	if err=VerifyCABackup(data,testControlPlaneID,"wrong",pass,now);err==nil{t.Fatal("wrong fingerprint accepted")}
	if err=RestoreCABackup(dst,data,testControlPlaneID,fp,pass,now);err!=nil{t.Fatal(err)}
	restored,err:=LoadStoredCA(dst,testControlPlaneID,now)
	if err!=nil||!bytes.Equal(restored.CertificatePEM(),ca.CertificatePEM()){t.Fatal("restored CA differs",err)}
	if err=RestoreCABackup(dst,data,testControlPlaneID,fp,pass,now);err==nil{t.Fatal("existing CA overwritten")}
}

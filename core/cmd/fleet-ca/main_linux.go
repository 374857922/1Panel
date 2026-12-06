//go:build linux

// fleet-ca provisions an explicit local CA; it never sends the private key
// over HTTP or silently replaces a missing/corrupt existing CA.
package main

import (
	"bytes"
	"errors"
	"flag"
	"io"
	"fmt"
	"os"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
)

func main(){
	dir:=flag.String("dir","","existing absolute 0700 directory owned by service user")
	id:=flag.String("control-plane-id","","stable control plane UUID")
	backup:=flag.String("backup-file","","absolute backup path in a protected 0700 directory")
	fingerprint:=flag.String("expected-fingerprint","","independently recorded CA SHA-256 fingerprint")
	flag.Parse()
	if flag.NArg()!=1{fmt.Fprintln(os.Stderr,"usage: fleet-ca -dir PATH -control-plane-id UUID init|check|backup|verify-backup|restore");os.Exit(2)}
	now:=time.Now().UTC().Truncate(time.Second)
	var err error
	switch flag.Arg(0){
	case "init":
		var ca *fleet.CertificateAuthority
		ca,err=fleet.NewCertificateAuthority(*id,now,5*365*24*time.Hour)
		if err==nil{err=fleet.SaveNewCA(*dir,ca)}
	case "check":
		_,err=fleet.LoadStoredCA(*dir,*id,now)
	case "backup","verify-backup","restore":
		err=runBackup(flag.Arg(0),*dir,*id,*backup,*fingerprint,now)
	default:fmt.Fprintln(os.Stderr,"unknown operation");os.Exit(2)
	}
	if err!=nil{fmt.Fprintln(os.Stderr,"Fleet CA operation failed:",err);os.Exit(1)}
	fmt.Println("Fleet CA",flag.Arg(0),"successful")
}

func runBackup(action,dir,id,path,fingerprint string,now time.Time)error{
	// A terminal could echo a secret; require a pipe or protected redirected
	// input. Never accept a passphrase in argv, environment or HTTP.
	st,err:=os.Stdin.Stat()
	if err!=nil||st.Mode()&os.ModeCharDevice!=0{return errors.New("provide the backup passphrase via stdin pipe")}
	pass,err:=io.ReadAll(io.LimitReader(os.Stdin,1026))
	if err!=nil{return err}
	defer clear(pass)
	pass=bytes.TrimSuffix(pass,[]byte("\n"))
	pass=bytes.TrimSuffix(pass,[]byte("\r"))
	if len(pass)<12||len(pass)>1024{return errors.New("passphrase length must be 12 to 1024 bytes")}
	switch action{
	case "backup":
		ca,err:=fleet.LoadStoredCA(dir,id,now)
		if err!=nil{return err}
		fp,err:=fleet.CertificateFingerprint(ca.CertificatePEM())
		if err!=nil{return err}
		data,err:=fleet.EncryptStoredCABackup(dir,id,pass,now)
		if err!=nil{return err}
		// Verify the encrypted backup before publishing.
		if err=fleet.VerifyCABackup(data,id,fp,pass,now);err!=nil{return err}
		if err=fleet.SaveCABackupFile(path,data);err!=nil{return err}
		fmt.Println("Record CA fingerprint separately:",fp)
		return nil
	case "verify-backup","restore":
		if fingerprint==""{return errors.New("expected CA fingerprint required")}
		data,err:=fleet.ReadCABackupFile(path)
		if err!=nil{return err}
		if action=="verify-backup"{return fleet.VerifyCABackup(data,id,fingerprint,pass,now)}
		return fleet.RestoreCABackup(dir,data,id,fingerprint,pass,now)
	default:return errors.New("unsupported backup action")
	}
}

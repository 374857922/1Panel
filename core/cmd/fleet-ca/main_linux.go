//go:build linux

// fleet-ca provisions an explicit local CA; it never sends the private key
// over HTTP or silently replaces a missing/corrupt existing CA.
package main

import (
	"bytes"
	"errors"
	"encoding/json"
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
	stage:=flag.String("next-dir","","separate existing protected candidate CA directory")
	nextFP:=flag.String("next-fingerprint","","independently recorded candidate CA fingerprint")
	overlap:=flag.Duration("overlap",7*24*time.Hour,"bounded CA overlap (1h to 30d)")
	flag.Parse()
	if flag.NArg()!=1{fmt.Fprintln(os.Stderr,"usage: fleet-ca -dir PATH -control-plane-id UUID init|check|backup|verify-backup|restore|prepare-transition|verify-transition");os.Exit(2)}
	now:=time.Now().UTC().Truncate(time.Second)
	var err error
	switch flag.Arg(0){
	case "init":
		var ca *fleet.CertificateAuthority
		ca,err=fleet.NewCertificateAuthority(*id,now,5*365*24*time.Hour)
		if err==nil{err=fleet.SaveNewCA(*dir,ca)}
	case "check":
		_,err=fleet.LoadStoredCA(*dir,*id,now)
	case "prepare-transition":
		err=prepareTransition(*dir,*stage,*id,*fingerprint,*nextFP,*overlap,now)
		if err==nil{return} // stdout contains only the signed public JSON
	case "verify-transition":
		err=verifyTransition(*id,*fingerprint,*nextFP,now)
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

func prepareTransition(dir,nextDir,id,oldFP,newFP string,overlap time.Duration,now time.Time)error{
	if dir==nextDir||oldFP==""||newFP==""{return errors.New("separate CA directories and both confirmed fingerprints required")}
	old,err:=fleet.LoadStoredCA(dir,id,now);if err!=nil{return err}
	next,err:=fleet.LoadStoredCA(nextDir,id,now);if err!=nil{return err}
	v,err:=fleet.PrepareCATransition(old,next,id,now,overlap);if err!=nil{return err}
	if _,err=fleet.VerifyCATransition(v,id,oldFP,newFP,now);err!=nil{return err}
	return json.NewEncoder(os.Stdout).Encode(v)
}
func verifyTransition(id,oldFP,newFP string,now time.Time)error{
	var v fleet.CATransition
	dec:=json.NewDecoder(io.LimitReader(os.Stdin,65537))
	dec.DisallowUnknownFields()
	if err:=dec.Decode(&v);err!=nil{return err}
	var extra any
	if err:=dec.Decode(&extra);!errors.Is(err,io.EOF){return errors.New("invalid transition input")}
	_,err:=fleet.VerifyCATransition(v,id,oldFP,newFP,now)
	return err
}

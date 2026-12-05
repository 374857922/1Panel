//go:build linux

// fleet-ca provisions an explicit local CA; it never sends the private key
// over HTTP or silently replaces a missing/corrupt existing CA.
package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
)

func main(){
	dir:=flag.String("dir","","existing absolute 0700 directory owned by service user")
	id:=flag.String("control-plane-id","","stable control plane UUID")
	flag.Parse()
	if flag.NArg()!=1{fmt.Fprintln(os.Stderr,"usage: fleet-ca -dir PATH -control-plane-id UUID init|check");os.Exit(2)}
	now:=time.Now().UTC().Truncate(time.Second)
	var err error
	switch flag.Arg(0){
	case "init":
		var ca *fleet.CertificateAuthority
		ca,err=fleet.NewCertificateAuthority(*id,now,5*365*24*time.Hour)
		if err==nil{err=fleet.SaveNewCA(*dir,ca)}
	case "check":
		_,err=fleet.LoadStoredCA(*dir,*id,now)
	default:fmt.Fprintln(os.Stderr,"unknown operation");os.Exit(2)
	}
	if err!=nil{fmt.Fprintln(os.Stderr,"Fleet CA operation failed:",err);os.Exit(1)}
	fmt.Println("Fleet CA",flag.Arg(0),"successful")
}

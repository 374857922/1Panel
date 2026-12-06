//go:build linux

package adminapi

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestSSHCompensationFilesystem(t *testing.T){
	// The production script is relocated to a disposable test directory.
	// systemd and process probes are controlled fixtures; inode/hash checks,
	// links, synchronization, file modes and removal run on a real filesystem.
	for _,scenario:=range []string{"clean","receipt-only","foreign-same-content","changed-content","symlink","no-receipt","service-present","pairing-present"}{
		t.Run(scenario,func(t *testing.T){
			dir:=t.TempDir()
			content:="test-only executable\n"
			hash:=fmt.Sprintf("%x",sha256.Sum256([]byte(content)))
			id:="a1b2c3d4-e5f6-4789-8abc-0123456789ab"
			dest:=filepath.Join(dir,"fleet-agent")
			receipt:=filepath.Join(dir,".fleet-enroll-"+id)
			pairing:=filepath.Join(dir,"agent-pairing.json")
			fakeBin:=filepath.Join(dir,"bin")
			if err:=os.Mkdir(fakeBin,0700);err!=nil{t.Fatal(err)}
			state:="not-found"
			if scenario=="service-present"{state="loaded"}
			for name,body:=range map[string]string{"systemctl":"#!/bin/sh\nprintf '%s\\n' "+state+"\n","pgrep":"#!/bin/sh\nexit 1\n"}{
				if err:=os.WriteFile(filepath.Join(fakeBin,name),[]byte(body),0700);err!=nil{t.Fatal(err)}
			}
			relocate:=func(script string)string{
				script=strings.ReplaceAll(script,"for p in /usr /usr/local /usr/local/sbin;","for p in /usr/local/sbin;")
				script=strings.ReplaceAll(script,"/usr/local/sbin",dir)
				script=strings.ReplaceAll(script,"/etc/1panel/fleet-agent/agent-pairing.json",pairing)
				script=strings.ReplaceAll(script," = 0;"," = "+strconv.Itoa(os.Geteuid())+";")
				script=strings.ReplaceAll(script," = 0 &&"," = "+strconv.Itoa(os.Geteuid())+" &&")
				return script
			}
			run:=func(script,input string)error{
				t.Helper()
				cmd:=exec.Command("sh","-c",relocate(script))
				cmd.Env=append(os.Environ(),"PATH="+fakeBin+":"+os.Getenv("PATH"))
				cmd.Stdin=strings.NewReader(input)
				out,err:=cmd.CombinedOutput()
				if err!=nil{t.Logf("script rejected: %v %s",err,out)}
				return err
			}
			pub,err:=sshPublishScript(id,hash);if err!=nil{t.Fatal(err)}
			rollback,err:=sshCompensateScript(id,hash);if err!=nil{t.Fatal(err)}
			if err=run(pub,content);err!=nil{t.Fatal("publish failed",err)}
			a,err:=os.Stat(dest);if err!=nil{t.Fatal(err)}
			b,err:=os.Stat(receipt);if err!=nil||!os.SameFile(a,b){t.Fatal("receipt does not own destination",err)}
			switch scenario{
			case "receipt-only":
				if err=os.Remove(dest);err!=nil{t.Fatal(err)}
			case "foreign-same-content":
				if err=os.Remove(dest);err!=nil{t.Fatal(err)}
				if err=os.WriteFile(dest,[]byte(content),0755);err!=nil{t.Fatal(err)}
			case "changed-content":
				if err=os.WriteFile(dest,[]byte("changed"),0755);err!=nil{t.Fatal(err)}
			case "symlink":
				if err=os.Remove(dest);err!=nil{t.Fatal(err)}
				if err=os.Symlink(receipt,dest);err!=nil{t.Fatal(err)}
			case "no-receipt":
				if err=os.Remove(receipt);err!=nil{t.Fatal(err)}
			case "pairing-present":
				if err=os.WriteFile(pairing,[]byte("fixture"),0600);err!=nil{t.Fatal(err)}
			}
			err=run(rollback,"")
			if scenario=="clean"||scenario=="receipt-only"{
				if err!=nil{t.Fatal("owned artifact cleanup failed",err)}
				for _,p:=range []string{dest,receipt}{
					if _,err=os.Lstat(p);!os.IsNotExist(err){t.Fatal("artifact remained",p,err)}
				}
				if err=run(rollback,"");err!=nil{t.Fatal("cleanup retry was not idempotent",err)}
			}else{
				if err==nil{t.Fatal("unsafe cleanup accepted")}
				if _,err=os.Lstat(dest);err!=nil{t.Fatal("foreign or in-use destination removed",err)}
			}
		})
	}
}

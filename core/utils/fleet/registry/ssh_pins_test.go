package registry

import (
	"context"
	"errors"
	"testing"
	"encoding/base64"
	"bytes"
	"time"
)

func TestSSHHostPinPersistence(t *testing.T) {
	s,db,_:=setup(t)
	if err:=MigrateSSHHostPins(db);err!=nil{t.Fatal(err)}
	m:=&Management{store:s}
	ctx:=context.Background()
	addr:="10.0.0.2:22"
	one:="SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	two:="SHA256:"+base64.RawStdEncoding.EncodeToString(bytes.Repeat([]byte{1},32))
	if err:=m.CheckSSHPin(ctx,addr,one);err!=nil{t.Fatal(err)}
	if err:=m.PinSSHHost(ctx,addr,one,"admin");err!=nil{t.Fatal(err)}
	m=NewManagement(db)
	if err:=m.PinSSHHost(ctx,addr,one,"admin");err!=nil{t.Fatal(err)}
	if err:=m.CheckSSHPin(ctx,addr,two);!errors.Is(err,ErrStateConflict){t.Fatal("changed key accepted",err)}
	if err:=m.PinSSHHost(ctx,addr,two,"admin");!errors.Is(err,ErrStateConflict){t.Fatal("pin overwritten",err)}
}

func TestSSHEnrollmentTargetConflict(t *testing.T){
	s,db,csr:=setup(t)
	if err:=MigrateManagement(db);err!=nil{t.Fatal(err)}
	m:=&Management{store:s}
	ctx:=context.Background()
	ep:="https://10.0.0.2:9443"
	if err:=m.CheckSSHEnrollmentTarget(ctx,"edge",ep);err!=nil{t.Fatal(err)}
	i,err:=m.Issue(ctx,"admin","edge",ep,time.Minute)
	if err!=nil{t.Fatal(err)}
	if _,err=m.Consume(ctx,"admin",i.Token,csr);err!=nil{t.Fatal(err)}
	for _,v:=range [][2]string{{"edge","https://10.0.0.3:9443"},{"edge-2",ep}}{
		if err=m.CheckSSHEnrollmentTarget(ctx,v[0],v[1]);!errors.Is(err,ErrStateConflict){t.Fatal("conflict missed",err)}
	}
}

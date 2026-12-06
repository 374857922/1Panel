package registry

import (
	"context"
	"errors"
	"testing"
	"encoding/base64"
	"bytes"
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

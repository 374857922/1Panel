package adminapi

import (
	"testing"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"context"
	"strconv"
	"sync/atomic"
	"time"
	"golang.org/x/crypto/ssh"
)

func TestNormalizeSSHEnrollRequest(t *testing.T) {
	req, ep, err := normalizeSSHEnrollRequest(sshEnrollRequest{
		Name:        "edge-1",
		Endpoint:    "https://10.0.0.2:9443",
		SSHPassword: "secret",
		SSHHostFingerprint: "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
	})
	if err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
	if req.SSHHost != "10.0.0.2" || req.SSHPort != 22 || req.SSHUser != "root" || req.AuthMode != "password" || ep.URL() != "https://10.0.0.2:9443" {
		t.Fatalf("unexpected normalized values: %+v %s", req, ep.URL())
	}

	cases := []sshEnrollRequest{
		{Name: "", Endpoint: "https://10.0.0.2:9443", SSHPassword: "x"},
		{Name: "edge-1", Endpoint: "https://8.8.8.8:9443", SSHPassword: "x"},
		{Name: "edge-1", Endpoint: "https://10.0.0.2:9443", SSHUser: "bad;user", SSHPassword: "x"},
		{Name: "edge-1", Endpoint: "https://10.0.0.2:9443", SSHPort: 70000, SSHPassword: "x"},
		{Name: "edge-1", Endpoint: "https://10.0.0.2:9443", AuthMode: "password"},
		{Name: "edge-1", Endpoint: "https://10.0.0.2:9443", AuthMode: "key"},
		{Name: "edge-1", Endpoint: "https://10.0.0.2:9443", SSHHost: "10.0.0.2;id", SSHPassword: "x"},
	}
	for i, tc := range cases {
		tc.SSHHostFingerprint = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
		if _, _, err := normalizeSSHEnrollRequest(tc); err == nil {
			t.Fatalf("case %d accepted invalid ssh enroll request", i)
		}
	}
}

func TestNormalizeTargetArch(t *testing.T) {
	if a, ok := normalizeTargetArch("x86_64"); !ok || a != "amd64" {
		t.Fatalf("x86_64 failed: %q %v", a, ok)
	}
	if a, ok := normalizeTargetArch("aarch64"); !ok || a != "arm64" {
		t.Fatalf("aarch64 failed: %q %v", a, ok)
	}
	if _, ok := normalizeTargetArch("armv7l"); ok {
		t.Fatal("unsupported arch accepted")
	}
}

func TestPinnedSSHHostKey(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil { t.Fatal(err) }
	key, err := ssh.NewPublicKey(pub)
	if err != nil { t.Fatal(err) }
	fp := ssh.FingerprintSHA256(key)
	called := false
	cb := pinnedSSHHostKey(fp,func(got string)error{called=true; if got!=fp {t.Fatal("wrong key")};return nil})
	if err:=cb("",nil,key); err!=nil || !called {t.Fatal("pinned key rejected",err)}
	called=false
	cb = pinnedSSHHostKey("SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",func(string)error{called=true;return nil})
	if err:=cb("",nil,key); err==nil || called {t.Fatal("changed key accepted")}
	for _, user := range []string{"root","ubuntu","debian"} {
		_,_,err:=normalizeSSHEnrollRequest(sshEnrollRequest{Name:"edge",Endpoint:"https://10.0.0.2:9443",SSHUser:user,SSHPassword:"secret",SSHHostFingerprint:fp})
		if err!=nil {t.Fatal("valid user rejected",user,err)}
	}
	if _,_,err:=normalizeSSHEnrollRequest(sshEnrollRequest{Name:"edge",Endpoint:"https://10.0.0.2:9443",SSHPassword:"secret"});err==nil {t.Fatal("missing fingerprint accepted")}
}

func TestSSHHostMismatchBeforePasswordAuth(t *testing.T) {
	_, priv, err:=ed25519.GenerateKey(rand.Reader)
	if err!=nil{t.Fatal(err)}
	signer,err:=ssh.NewSignerFromKey(priv)
	if err!=nil{t.Fatal(err)}
	var authCalls atomic.Int32
	cfg:=&ssh.ServerConfig{PasswordCallback:func(ssh.ConnMetadata,[]byte)(*ssh.Permissions,error){authCalls.Add(1);return nil,nil}}
	cfg.AddHostKey(signer)
	listener,err:=net.Listen("tcp","127.0.0.1:0")
	if err!=nil{t.Fatal(err)}
	defer listener.Close()
	done:=make(chan struct{})
	go func(){
		defer close(done)
		raw,e:=listener.Accept();if e!=nil{return}
		defer raw.Close()
		_ = raw.SetDeadline(time.Now().Add(5*time.Second))
		conn,_,_,e:=ssh.NewServerConn(raw,cfg);if e==nil{conn.Close()}
	}()
	host,portText,_:=net.SplitHostPort(listener.Addr().String())
	port,_:=strconv.Atoi(portText)
	ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel()
	target,e:=dialTargetSSH(ctx,sshEnrollRequest{SSHHost:host,SSHPort:port,SSHUser:"root",AuthMode:"password",SSHPassword:"test-only-secret",SSHHostFingerprint:"SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"},func(string)error{return nil})
	if target!=nil{target.Close()}
	if e==nil{t.Fatal("untrusted key accepted")}
	select{case <-done:case <-ctx.Done():t.Fatal("SSH handshake did not terminate")}
	if authCalls.Load()!=0{t.Fatal("password was sent to untrusted host")}
}

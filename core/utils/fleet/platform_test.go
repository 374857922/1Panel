package fleet

import (
	"strings"
	"testing"
)
func TestPlatformRelease(t *testing.T){
	id,v,n:=parseOSRelease(strings.NewReader("ID=ol\nVERSION_ID=\"9.5\"\nPRETTY_NAME=\"Oracle Linux Server 9.5\"\n"))
	if id!="ol"||v!="9.5"||n!="Oracle Linux Server 9.5"{t.Fatalf("%q %q %q",id,v,n)}
	id,v,n=parseOSRelease(strings.NewReader("ID=$(touch /tmp/never)\nVERSION_ID="+strings.Repeat("9",65)+"\nPRETTY_NAME=bad\x01name\n"))
	if id!=""||v!=""||n!=""{t.Fatal("invalid data accepted")}
	id,v,n=parseOSRelease(strings.NewReader("ID=openEuler\nVERSION_ID=\"24.03\"\nPRETTY_NAME=\"openEuler 24.03 LTS\"\n"))
	if id!="openeuler"||v!="24.03"||n!="openEuler 24.03 LTS"{t.Fatalf("openEuler normalization %q %q %q",id,v,n)}
	p:=CurrentPlatform()
	if p.OS==""||p.Arch==""||!p.validDistribution(){t.Fatalf("invalid current platform %+v",p)}
}

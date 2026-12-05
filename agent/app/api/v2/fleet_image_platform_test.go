package v2
import "testing"
func TestFleetLocalImagePlatform(t *testing.T){
	for _,v:=range []struct{os,arch,variant,hostOS,hostArch,want string}{
		{"linux","arm64","v8","linux","aarch64","match"},
		{"linux","amd64","","linux","x86_64","match"},
		{"linux","amd64","","linux","arm64","mismatch"},
		{"windows","amd64","","linux","amd64","mismatch"},
		{"linux","arm64","v9","linux","arm64","variant_unverified"},
		{"linux","","","linux","arm64","unknown"},
	}{if got:=localPlatformMatch(v.os,v.arch,v.variant,v.hostOS,v.hostArch);got!=v.want{t.Fatalf("%+v: %s",v,got)}}
}

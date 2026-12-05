package fleet

import (
	"bufio"
	"io"
	"os"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Platform struct {
	OS string `json:"os"`
	Arch string `json:"arch"`
	Distribution string `json:"distribution,omitempty"`
	DistributionVersion string `json:"distributionVersion,omitempty"`
	DistributionName string `json:"distributionName,omitempty"`
}

func CurrentPlatform() Platform {
	p:=Platform{OS:runtime.GOOS,Arch:runtime.GOARCH}
	if p.OS!="linux"{return p}
	for _,path:=range []string{"/etc/os-release","/usr/lib/os-release"}{
		f,err:=os.Open(path);if err!=nil{continue}
		id,version,name:=parseOSRelease(f);f.Close()
		p.Distribution,p.DistributionVersion,p.DistributionName=id,version,name
		break
	}
	return p
}

// os-release is data, never a shell program. Only three display fields
// are collected; malformed or excessive values are discarded.
func parseOSRelease(r io.Reader)(id,version,name string){
	scan:=bufio.NewScanner(io.LimitReader(r,64<<10))
	seen:=map[string]bool{}
	for scan.Scan(){
		line:=strings.TrimSpace(scan.Text())
		key,value,ok:=strings.Cut(line,"=")
		if !ok||seen[key]{continue}
		if key!="ID"&&key!="VERSION_ID"&&key!="PRETTY_NAME"{continue}
		seen[key]=true
		value=strings.TrimSpace(value)
		if len(value)>=2&&(value[0]=='"'&&value[len(value)-1]=='"'||value[0]=='\''&&value[len(value)-1]=='\''){value=value[1:len(value)-1]}
		if !validPlatformText(value,128){continue}
		switch key{
		case "ID":value=strings.ToLower(value);if validDistroID(value){id=value}
		case "VERSION_ID":if len(value)<=64{version=value}
		case "PRETTY_NAME":name=value
		}
	}
	if scan.Err()!=nil{return "","",""}
	return
}

func validDistroID(s string)bool{
	if len(s)>64{return false}
	for _,c:=range s{if !(c>='a'&&c<='z'||c>='0'&&c<='9'||c=='_'||c=='-'||c=='.'){return false}}
	return true
}
func validPlatformText(s string,max int)bool{
	if len(s)>max||!utf8.ValidString(s){return false}
	for _,r:=range s{if !unicode.IsPrint(r){return false}}
	return true
}
func(p Platform) validDistribution()bool{
	return validDistroID(p.Distribution)&&validPlatformText(p.DistributionVersion,64)&&validPlatformText(p.DistributionName,128)
}

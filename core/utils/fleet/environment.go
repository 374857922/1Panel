package fleet

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Environment is advisory inventory, not an authorization decision or
// proof that a firewall/network provider is active. Never execute tools.
type Environment struct {
	PackageManagers []string `json:"packageManagers"`
	FirewallTools []string `json:"firewallTools"`
	NetworkTools []string `json:"networkTools"`
	Systemd bool `json:"systemd"`
	SELinux string `json:"selinux"`
	DockerSocket bool `json:"dockerSocket"`
	NativeAgentSocket bool `json:"nativeAgentSocket"`
}

var packageTools=[]string{"apt-get","dnf","yum","zypper","apk","pacman"}
var firewallTools=[]string{"firewall-cmd","ufw","nft","iptables"}
var networkTools=[]string{"ip","netplan","nmcli","networkctl","ifup"}

func detectTools(names []string, exists func(string)bool)[]string{
	out:=make([]string,0,len(names))
	for _,name:=range names{if exists(name){out=append(out,name)}}
	return out
}
func toolExists(name string)bool{
	for _,dir:=range []string{"/usr/sbin","/usr/bin","/sbin","/bin","/usr/local/sbin","/usr/local/bin"}{
		if st,err:=os.Stat(filepath.Join(dir,name));err==nil&&st.Mode().IsRegular()&&st.Mode().Perm()&0111!=0{return true}
	}
	return false
}
func socketExists(path string)bool{
	st,err:=os.Stat(path)
	return err==nil&&st.Mode()&os.ModeSocket!=0
}
func CurrentEnvironment() *Environment{
	if runtime.GOOS!="linux"{return nil}
	e:=&Environment{PackageManagers:detectTools(packageTools,toolExists),FirewallTools:detectTools(firewallTools,toolExists),NetworkTools:detectTools(networkTools,toolExists),SELinux:"unknown"}
	if st,err:=os.Stat("/run/systemd/system");err==nil&&st.IsDir(){e.Systemd=toolExists("systemctl")}
	if b,err:=os.ReadFile("/sys/fs/selinux/enforce");err==nil{
		switch strings.TrimSpace(string(b)){case "1":e.SELinux="enforcing";case "0":e.SELinux="permissive"}
	}
	// A hidden SELinux filesystem is not proof of disabled enforcement.
	e.DockerSocket=socketExists("/var/run/docker.sock")
	e.NativeAgentSocket=socketExists(DefaultPanelAgentSocket)
	return e
}
func validToolList(got,allowed []string)bool{
	if len(got)>len(allowed){return false}
	seen:=map[string]bool{}
	for _,name:=range got{
		found:=false
		for _,a:=range allowed{if name==a{found=true;break}}
		if !found||seen[name]{return false};seen[name]=true
	}
	return true
}
func(e *Environment)valid()bool{
	return e!=nil&&validToolList(e.PackageManagers,packageTools)&&validToolList(e.FirewallTools,firewallTools)&&validToolList(e.NetworkTools,networkTools)&&(e.SELinux=="unknown"||e.SELinux=="enforcing"||e.SELinux=="permissive")
}

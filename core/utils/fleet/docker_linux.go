//go:build linux

package fleet

import (
	"context"
	"net"
	"net/http"
	"os"
	"time"
)

// NewLocalDockerBackend is explicit opt-in and requires access to the local
// root-equivalent Docker socket. No TCP socket or DOCKER_HOST is consulted.
func NewLocalDockerBackend()(DockerBackend,error){
	const socket="/var/run/docker.sock"
	st,err:=os.Stat(socket)
	if err!=nil||st.Mode()&os.ModeSocket==0{return nil,ErrDockerUnavailable}
	dial:=&net.Dialer{Timeout:2*time.Second}
	client:=&http.Client{Timeout:30*time.Second,Transport:&http.Transport{
		DisableKeepAlives:true,
		MaxResponseHeaderBytes:64<<10,
		DialContext:func(ctx context.Context,network,addr string)(net.Conn,error){
			if addr!="docker:80"{return nil,ErrDockerUnavailable}
			return dial.DialContext(ctx,"unix",socket)
		},
	},CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}
	return dockerEngine{client:client},nil
}

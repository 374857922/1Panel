//go:build linux

package fleet

import (
	"context"
	"os"
	"testing"
	"time"
)

// Runs only with an explicitly supplied disposable CI container ID.
// Never selects arbitrary pre-existing containers for mutation.
func TestDockerEngineLive(t *testing.T){
	id:=os.Getenv("FLEET_TEST_DISPOSABLE_CONTAINER")
	if id==""{t.Skip("disposable Docker fixture not supplied")}
	d,err:=NewLocalDockerBackend();if err!=nil{t.Fatal(err)}
	ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
	state:=func(want string){
		t.Helper()
		list,e:=d.List(ctx);if e!=nil{t.Fatal(e)}
		for _,c:=range list{if c.ID==id{if c.State!=want{t.Fatalf("state %s want %s",c.State,want)};return}}
		t.Fatal("disposable fixture not found")
	}
	state("running")
	for _,v:=range []struct{action,state string}{{"stop","exited"},{"start","running"},{"restart","running"}}{
		if err=d.Operate(ctx,ContainerAction{ID:id,Action:v.action});err!=nil{t.Fatal(err)}
		state(v.state)
	}
}

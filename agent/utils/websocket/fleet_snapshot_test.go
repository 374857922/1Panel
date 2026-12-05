package websocket

import "testing"

func TestFleetProcessSnapshotRejectsUnsupported(t *testing.T) {
	for _,kind:=range []string{"","wget","unknown"}{
		if _,err:=ProcessSnapshot(WsInput{Type:kind});err==nil{t.Fatalf("accepted unsupported snapshot %q",kind)}
	}
}

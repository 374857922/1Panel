package adminapi

import (
	"encoding/json"
	"testing"
)
func TestPrepareBackupSchedule(t *testing.T){
	input:=map[string]any{"name":"fleet-daily","type":"directory","spec":"0 3 * * *","sourceDir":"/opt/data","sourceAccountIDs":"1,2","downloadAccountID":1,"retainCopies":7,"retryTimes":2,"timeout":3600}
	prepare:=func(confirm bool)error{b,_:=json.Marshal(input);_,err:=prepareNativeBody("backup.schedule",b,confirm);return err}
	if err:=prepare(true);err!=nil{t.Fatal(err)}
	if err:=prepare(false);err==nil{t.Fatal("missing confirmation")}
	for key,bad:=range map[string]any{"type":"shell","spec":"@every 1s","name":"../../tmp","sourceDir":"/","sourceAccountIDs":"2","retainCopies":0,"retryTimes":6,"timeout":0}{
		old:=input[key];input[key]=bad
		if err:=prepare(true);err==nil{t.Fatalf("accepted %s=%v",key,bad)}
		input[key]=old
	}
	input["command"]="echo unsafe"
	if err:=prepare(true);err==nil{t.Fatal("accepted non-backup field")}
}

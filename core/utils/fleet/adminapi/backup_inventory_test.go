package adminapi
import (
	"encoding/json"
	"strings"
	"testing"
)
func TestBackupInventoryProjection(t *testing.T){
	var page backupPolicyPage
	raw:=`{"total":3,"items":[{"id":1,"type":"directory","name":"backup","secret":"private-key","script":"private-command","args":"private-args"},{"id":2,"type":"shell","name":"script"},{"id":3,"type":"snapshot","name":"snapshot"}]}`
	if err:=json.Unmarshal([]byte(raw),&page);err!=nil{t.Fatal(err)}
	got:=backupOnly(page.Items)
	if len(got)!=2||got[0].ID!=1||got[1].ID!=3{t.Fatalf("unexpected %+v",got)}
	data,_:=json.Marshal(got)
	if strings.Contains(string(data),"private-")||strings.Contains(string(data),"secret"){t.Fatal("secret leaked")}
	for _,kind:=range []string{"shell","url","cutWebsiteLog","websiteStartStop",""}{if isBackupPolicy(kind){t.Fatal("non-backup accepted")}}
}

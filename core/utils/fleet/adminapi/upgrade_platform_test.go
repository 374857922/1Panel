package adminapi
import(
	"testing"
	"github.com/1Panel-dev/1Panel/core/utils/fleet"
)
func TestUpgradePreservesCapabilities(t *testing.T){
	before:=upgradeBaseline{Health:fleet.Health{NodeID:"edge",OS:"linux",Arch:"arm64",Version:"old",Capabilities:[]string{"panel-proxy","agent-upgrade"}}}
	h:=before.Health;h.Version="new"
	if !upgradeHealthMatches(h,before,"new"){t.Fatal("matching upgrade rejected")}
	h.Capabilities=[]string{"agent-upgrade"}
	if upgradeHealthMatches(h,before,"new"){t.Fatal("missing native bridge accepted")}
	h=before.Health;h.Version="new";h.Arch="amd64"
	if upgradeHealthMatches(h,before,"new"){t.Fatal("wrong platform accepted")}
	h=before.Health;h.Version="new";h.NodeID="other"
	if upgradeHealthMatches(h,before,"new"){t.Fatal("wrong node accepted")}
}

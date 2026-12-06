package adminapi

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBackupPolicyUpdateValidation(t *testing.T) {
	valid := backupPolicyUpdateRequest{
		Name:         "nightly-db",
		Type:         "database",
		Spec:         "0 2 * * *",
		RetainCopies: 7,
		RetryTimes:   2,
		Timeout:      3600,
	}
	if !validBackupPolicyUpdate(5, valid) {
		t.Fatal("valid backup policy update rejected")
	}
	badType := valid
	badType.Type = "shell"
	if validBackupPolicyUpdate(5, badType) {
		t.Fatal("non-backup cronjob type accepted")
	}
	badSpec := valid
	badSpec.Spec = "not-a-cron"
	if validBackupPolicyUpdate(5, badSpec) {
		t.Fatal("invalid cron spec accepted")
	}
	badAccount := valid
	badAccount.SourceAccountIDs = "1,2"
	badAccount.DownloadAccountID = 3
	if validBackupPolicyUpdate(5, badAccount) {
		t.Fatal("mismatched download account accepted")
	}
}

func TestVerifyBackupAccountIDs(t *testing.T) {
	options := []nativeBackupOption{{ID: 1}, {ID: 4}}
	if err := verifyBackupAccountIDs("1,4", 4, options); err != nil {
		t.Fatalf("existing accounts rejected: %v", err)
	}
	if err := verifyBackupAccountIDs("1,9", 1, options); err == nil {
		t.Fatal("missing source account accepted")
	}
	if err := verifyBackupAccountIDs("1,4", 9, options); err == nil {
		t.Fatal("missing download account accepted")
	}
}

func TestMergeBackupPolicyPreservesUntouchedNativeFields(t *testing.T) {
	current := map[string]json.RawMessage{
		"id":                json.RawMessage(`5`),
		"name":              json.RawMessage(`"nightly-db"`),
		"type":              json.RawMessage(`"database"`),
		"secret":            json.RawMessage(`"keep-this-secret"`),
		"sourceAccountIDs":  json.RawMessage(`"1"`),
		"downloadAccountID": json.RawMessage(`1`),
		"spec":              json.RawMessage(`"0 1 * * *"`),
		"retainCopies":      json.RawMessage(`3`),
		"retryTimes":        json.RawMessage(`1`),
		"timeout":           json.RawMessage(`600`),
	}
	req := backupPolicyUpdateRequest{
		Name:         "nightly-db",
		Type:         "database",
		Spec:         "30 3 * * *",
		RetainCopies: 14,
		RetryTimes:   3,
		Timeout:      1800,
	}
	merged, accs, dl, err := mergeBackupPolicyUpdate(current, req)
	if err != nil {
		t.Fatal(err)
	}
	if accs != "1" || dl != 1 {
		t.Fatalf("unexpected accounts %q %d", accs, dl)
	}
	if !strings.Contains(string(merged), `"keep-this-secret"`) || !strings.Contains(string(merged), `"30 3 * * *"`) {
		t.Fatalf("merged payload lost secret or spec: %s", string(merged))
	}
}

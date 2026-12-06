package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/gin-gonic/gin"
	"github.com/robfig/cron/v3"
)

type backupPolicyStatusRequest struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Status string `json:"status"`
}

type backupPolicyUpdateRequest struct {
	Name              string `json:"name"`
	Type              string `json:"type"`
	Spec              string `json:"spec"`
	RetainCopies      int    `json:"retainCopies"`
	RetryTimes        int    `json:"retryTimes"`
	Timeout           int    `json:"timeout"`
	SourceAccountIDs  string `json:"sourceAccountIDs,omitempty"`
	DownloadAccountID uint64 `json:"downloadAccountID,omitempty"`
}

type backupPolicyDeleteRequest struct {
	Name            string `json:"name"`
	Type            string `json:"type"`
	CleanData       bool   `json:"cleanData"`
	CleanRemoteData bool   `json:"cleanRemoteData"`
	Confirm         bool   `json:"confirm"`
}

type nativeBackupOption struct {
	ID uint64 `json:"id"`
}

func validBackupPolicyIdentity(id uint64, name, kind string) bool {
	return id > 0 && len(name) > 0 && len(name) <= 256 && isBackupPolicy(kind)
}

func validBackupPolicyUpdate(id uint64, req backupPolicyUpdateRequest) bool {
	if !validBackupPolicyIdentity(id, req.Name, req.Type) {
		return false
	}
	spec := strings.TrimSpace(req.Spec)
	if len(spec) == 0 || len(spec) > 128 || len(strings.Fields(spec)) != 5 || !scheduleExpression.MatchString(spec) {
		return false
	}
	parser := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)
	if _, err := parser.Parse(spec); err != nil {
		return false
	}
	if req.RetainCopies < 1 || req.RetainCopies > 1000 || req.RetryTimes < 0 || req.RetryTimes > 5 || req.Timeout < 60 || req.Timeout > 86400 {
		return false
	}
	if req.SourceAccountIDs != "" || req.DownloadAccountID != 0 {
		if !positiveAccountList(req.SourceAccountIDs, req.DownloadAccountID) {
			return false
		}
	}
	return true
}

func verifyBackupAccountIDs(accountIDs string, downloadID uint64, available []nativeBackupOption) error {
	if accountIDs == "" && downloadID == 0 {
		return nil
	}
	if !positiveAccountList(accountIDs, downloadID) {
		return errors.New("invalid backup account selection")
	}
	present := make(map[uint64]bool, len(available))
	for _, opt := range available {
		if opt.ID > 0 {
			present[opt.ID] = true
		}
	}
	for _, raw := range strings.Split(accountIDs, ",") {
		id, err := strconv.ParseUint(raw, 10, 64)
		if err != nil || !present[id] {
			return errors.New("backup account missing on target node")
		}
	}
	if !present[downloadID] {
		return errors.New("download backup account missing on target node")
	}
	return nil
}

func loadVerifiedBackupPolicyRaw(
	ctx context.Context,
	client *http.Client,
	endpoint fleet.AgentEndpoint,
	who string,
	id uint64,
	expectedName, expectedType string,
) (map[string]json.RawMessage, error) {
	body, _ := json.Marshal(map[string]uint64{"id": id})
	var current map[string]json.RawMessage
	if err := nativeJSON(ctx, client, endpoint, who, http.MethodPost, "/api/v2/cronjobs/load/info", body, &current); err != nil {
		return nil, errors.New("unavailable")
	}
	var loadedID uint64
	_ = json.Unmarshal(current["id"], &loadedID)
	loadedName := stringField(current, "name")
	loadedType := stringField(current, "type")
	if loadedID != id || loadedName != expectedName || loadedType != expectedType || !isBackupPolicy(loadedType) {
		return nil, errors.New("changed")
	}
	return current, nil
}

func mergeBackupPolicyUpdate(current map[string]json.RawMessage, req backupPolicyUpdateRequest) (json.RawMessage, string, uint64, error) {
	merged := make(map[string]json.RawMessage, len(current)+4)
	for k, v := range current {
		merged[k] = v
	}
	spec := strings.TrimSpace(req.Spec)
	specRaw, _ := json.Marshal(spec)
	retainRaw, _ := json.Marshal(req.RetainCopies)
	retryRaw, _ := json.Marshal(req.RetryTimes)
	timeoutRaw, _ := json.Marshal(req.Timeout)
	merged["spec"] = specRaw
	merged["specCustom"] = json.RawMessage("true")
	merged["retainCopies"] = retainRaw
	merged["retryTimes"] = retryRaw
	merged["timeout"] = timeoutRaw

	accountIDs := stringField(merged, "sourceAccountIDs")
	var downloadID uint64
	_ = json.Unmarshal(merged["downloadAccountID"], &downloadID)
	if req.SourceAccountIDs != "" || req.DownloadAccountID != 0 {
		accountIDs = req.SourceAccountIDs
		downloadID = req.DownloadAccountID
		accRaw, _ := json.Marshal(accountIDs)
		dlRaw, _ := json.Marshal(downloadID)
		merged["sourceAccountIDs"] = accRaw
		merged["downloadAccountID"] = dlRaw
	}
	encoded, err := json.Marshal(merged)
	return encoded, accountIDs, downloadID, err
}

func (a API) updateBackupPolicyStatus(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("policy"), 10, 64)
	var req backupPolicyStatusRequest
	if err != nil || !read(c, &req) {
		if err != nil {
			fail(c, 400, "FLEET_INVALID_INPUT")
		}
		return
	}
	if !validBackupPolicyIdentity(id, req.Name, req.Type) || (req.Status != "Enable" && req.Status != "Disable") {
		fail(c, 400, "FLEET_INVALID_INPUT")
		return
	}
	ctx := c.Request.Context()
	who := actor(c)
	node, _, err := a.eligibleNode(ctx, c.Param("id"), "panel-proxy")
	if err != nil {
		result(c, nil, err)
		return
	}
	client, endpoint, err := a.clientForNode(ctx, node)
	if err != nil {
		fail(c, 503, "FLEET_CLIENT_UNAVAILABLE")
		return
	}
	defer client.CloseIdleConnections()
	watch, stop := client.watch(ctx)
	defer stop()

	if _, err = loadVerifiedBackupPolicyRaw(watch, client.Client, endpoint, who, id, req.Name, req.Type); err != nil {
		if err.Error() == "changed" {
			fail(c, 409, "FLEET_BACKUP_POLICY_CHANGED")
			return
		}
		fail(c, 502, "FLEET_BACKUP_POLICY_UNAVAILABLE")
		return
	}

	op, err := a.Store.BeginNativeOperation(ctx, who, node, "backup", "policy-status", strconv.FormatUint(id, 10))
	if err != nil {
		result(c, nil, err)
		return
	}
	state := "unknown"
	defer func() { finishOperation(a.Store, c, op.ID, state) }()

	payload, _ := json.Marshal(map[string]any{"id": id, "status": req.Status})
	callCtx, cancel := context.WithTimeout(watch, 20*time.Second)
	status, raw, err := fleet.RemotePanelRequest(callCtx, client.Client, endpoint, who, http.MethodPost, "/api/v2/cronjobs/status", payload)
	cancel()
	outcome, _ := nativeResponseState(status, raw, err)
	if outcome != "confirmed" {
		state = outcome
		fail(c, 502, "FLEET_BACKUP_STATUS_FAILED")
		return
	}
	state = "confirmed"
	ok(c, gin.H{"operationId": op.ID, "state": state})
}

func (a API) updateBackupPolicy(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("policy"), 10, 64)
	var req backupPolicyUpdateRequest
	if err != nil || !read(c, &req) {
		if err != nil {
			fail(c, 400, "FLEET_INVALID_INPUT")
		}
		return
	}
	if !validBackupPolicyUpdate(id, req) {
		fail(c, 400, "FLEET_INVALID_INPUT")
		return
	}
	ctx := c.Request.Context()
	who := actor(c)
	node, _, err := a.eligibleNode(ctx, c.Param("id"), "panel-proxy")
	if err != nil {
		result(c, nil, err)
		return
	}
	client, endpoint, err := a.clientForNode(ctx, node)
	if err != nil {
		fail(c, 503, "FLEET_CLIENT_UNAVAILABLE")
		return
	}
	defer client.CloseIdleConnections()
	watch, stop := client.watch(ctx)
	defer stop()

	current, err := loadVerifiedBackupPolicyRaw(watch, client.Client, endpoint, who, id, req.Name, req.Type)
	if err != nil {
		if err.Error() == "changed" {
			fail(c, 409, "FLEET_BACKUP_POLICY_CHANGED")
			return
		}
		fail(c, 502, "FLEET_BACKUP_POLICY_UNAVAILABLE")
		return
	}

	// Preflight 1: validate cron expression natively on target node.
	specBody, _ := json.Marshal(map[string]string{"spec": strings.TrimSpace(req.Spec)})
	checkCtx, cancelCheck := context.WithTimeout(watch, 15*time.Second)
	st, respBody, err := fleet.RemotePanelRequest(checkCtx, client.Client, endpoint, who, http.MethodPost, "/api/v2/cronjobs/next", specBody)
	cancelCheck()
	if outcome, _ := nativeResponseState(st, respBody, err); outcome != "confirmed" {
		fail(c, 400, "FLEET_BACKUP_SPEC_INVALID")
		return
	}

	merged, accountIDs, downloadID, err := mergeBackupPolicyUpdate(current, req)
	if err != nil {
		fail(c, 400, "FLEET_INVALID_INPUT")
		return
	}

	// Preflight 2: verify referenced backup accounts exist on target node.
	if accountIDs != "" || downloadID != 0 {
		var options []nativeBackupOption
		optCtx, cancelOpt := context.WithTimeout(watch, 15*time.Second)
		err = nativeJSON(optCtx, client.Client, endpoint, who, http.MethodGet, "/api/v2/backups/options", nil, &options)
		cancelOpt()
		if err != nil {
			fail(c, 502, "FLEET_BACKUP_ACCOUNTS_UNAVAILABLE")
			return
		}
		if err = verifyBackupAccountIDs(accountIDs, downloadID, options); err != nil {
			fail(c, 400, "FLEET_BACKUP_ACCOUNT_NOT_FOUND")
			return
		}
	}

	op, err := a.Store.BeginNativeOperation(ctx, who, node, "backup", "policy-update", strconv.FormatUint(id, 10))
	if err != nil {
		result(c, nil, err)
		return
	}
	state := "unknown"
	defer func() { finishOperation(a.Store, c, op.ID, state) }()

	callCtx, cancel := context.WithTimeout(watch, 20*time.Second)
	status, raw, err := fleet.RemotePanelRequest(callCtx, client.Client, endpoint, who, http.MethodPost, "/api/v2/cronjobs/update", merged)
	cancel()
	outcome, _ := nativeResponseState(status, raw, err)
	if outcome != "confirmed" {
		state = outcome
		fail(c, 502, "FLEET_BACKUP_UPDATE_FAILED")
		return
	}
	state = "confirmed"
	ok(c, gin.H{"operationId": op.ID, "state": state})
}

func (a API) deleteBackupPolicy(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("policy"), 10, 64)
	var req backupPolicyDeleteRequest
	if err != nil || !read(c, &req) {
		if err != nil {
			fail(c, 400, "FLEET_INVALID_INPUT")
		}
		return
	}
	if !req.Confirm || !validBackupPolicyIdentity(id, req.Name, req.Type) {
		fail(c, 400, "FLEET_INVALID_INPUT")
		return
	}
	ctx := c.Request.Context()
	who := actor(c)
	node, _, err := a.eligibleNode(ctx, c.Param("id"), "panel-proxy")
	if err != nil {
		result(c, nil, err)
		return
	}
	client, endpoint, err := a.clientForNode(ctx, node)
	if err != nil {
		fail(c, 503, "FLEET_CLIENT_UNAVAILABLE")
		return
	}
	defer client.CloseIdleConnections()
	watch, stop := client.watch(ctx)
	defer stop()

	if _, err = loadVerifiedBackupPolicyRaw(watch, client.Client, endpoint, who, id, req.Name, req.Type); err != nil {
		if err.Error() == "changed" {
			fail(c, 409, "FLEET_BACKUP_POLICY_CHANGED")
			return
		}
		fail(c, 502, "FLEET_BACKUP_POLICY_UNAVAILABLE")
		return
	}

	op, err := a.Store.BeginNativeOperation(ctx, who, node, "backup", "policy-delete", strconv.FormatUint(id, 10))
	if err != nil {
		result(c, nil, err)
		return
	}
	state := "unknown"
	defer func() { finishOperation(a.Store, c, op.ID, state) }()

	payload, _ := json.Marshal(map[string]any{
		"ids":             []uint64{id},
		"cleanData":       req.CleanData,
		"cleanRemoteData": req.CleanRemoteData,
	})
	callCtx, cancel := context.WithTimeout(watch, 20*time.Second)
	status, raw, err := fleet.RemotePanelRequest(callCtx, client.Client, endpoint, who, http.MethodPost, "/api/v2/cronjobs/del", payload)
	cancel()
	outcome, _ := nativeResponseState(status, raw, err)
	if outcome != "confirmed" {
		state = outcome
		fail(c, 502, "FLEET_BACKUP_DELETE_FAILED")
		return
	}
	state = "confirmed"
	ok(c, gin.H{"operationId": op.ID, "state": state})
}

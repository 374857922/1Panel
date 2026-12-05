//go:build linux && !xpack && !enterprise

package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/1Panel-dev/1Panel/core/global"
	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
	"golang.org/x/sync/errgroup"
)

const fleetBackupCheckPageSize = 100

func checkFleetBackupUsed(name string) error {
	if global.DB == nil {
		return errors.New("Fleet registry unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	store := registry.NewManagement(global.DB)
	for after := ""; ; {
		nodes, err := store.List(ctx, registry.Search{State: registry.Approved, After: after, Limit: fleetBackupCheckPageSize})
		if err != nil {
			return err
		}
		if len(nodes) == 0 {
			return nil
		}
		route, err := fleetBackupCheckRoute(name)
		if err != nil {
			return err
		}
		checks, checkCtx := errgroup.WithContext(ctx)
		checks.SetLimit(4)
		for _, node := range nodes {
			if checkCtx.Err() != nil {
				break
			}
			checks.Go(func() error {
				return checkFleetBackupNode(checkCtx, node, route)
			})
		}
		if err := checks.Wait(); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(nodes) < fleetBackupCheckPageSize {
			return nil
		}
		after = nodes[len(nodes)-1].ID
	}
}

func fleetBackupCheckRoute(name string) (string, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", errors.New("invalid Fleet backup account name")
	}
	return "/api/v2/backups/check/" + url.PathEscape(name), nil
}

func checkFleetBackupNode(ctx context.Context, node registry.Node, route string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	entry, err := fleetProxyClients.client(ctx, global.DB, node.Name)
	if err != nil {
		return fmt.Errorf("Fleet backup check for %s: %s", node.Name, err.message)
	}
	if target := entry.key.target; target.ID != node.ID || target.ProbeGeneration != node.ProbeGeneration {
		return fmt.Errorf("Fleet backup check for %s: node changed", node.Name)
	}
	status, body, callErr := fleet.RemotePanelRequest(ctx, entry.client, entry.endpoint, "fleet-backup-check", http.MethodGet, route, nil)
	if callErr != nil || status != http.StatusOK {
		return fmt.Errorf("Fleet backup check for %s failed with HTTP status %d", node.Name, status)
	}
	if !fleetBackupUnused(body) {
		return fmt.Errorf("Fleet backup check for %s did not confirm that the account is unused", node.Name)
	}
	return nil
}


func fleetBackupUnused(body []byte) bool {
	var reply struct {
		Code int `json:"code"`
		Data struct {
			ReferenceCheckVersion int `json:"referenceCheckVersion"`
		} `json:"data"`
	}
	return json.Unmarshal(body, &reply) == nil && reply.Code == http.StatusOK && reply.Data.ReferenceCheckVersion == 1
}

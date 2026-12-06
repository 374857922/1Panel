package hostnetwork

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const routeJournalMax = 4 << 20
const routeJournalDir = "/etc/1panel/fleet-network-guard"
const routeJournalName = "route.json"

type routeGuardFile struct {
	Path          string
	Before, After []byte
	Mode          os.FileMode
}

type routeGuardRecord struct {
	Token, Backend, Device, MAC string
	Files                       []routeGuardFile
	Change                      PersistentChange
}

func privateRouteJournalDir(create bool) error {
	if create {
		if err := os.Mkdir(routeJournalDir, 0700); err != nil {
			if !os.IsExist(err) {
				return err
			}
		} else {
			// Persist the directory itself before relying on its journal.
			parent, e := os.Open(filepath.Dir(routeJournalDir))
			if e != nil {
				return e
			}
			e = errors.Join(parent.Sync(), parent.Close())
			if e != nil {
				return e
			}
		}
	}
	st, err := os.Lstat(routeJournalDir)
	if err != nil {
		return err
	}
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 || !st.IsDir() || st.Mode().Perm() != 0700 {
		return errors.New("unsafe route rollback journal directory")
	}
	return nil
}

func syncRouteJournalDir() error {
	d, err := os.Open(routeJournalDir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func allowedRouteConfig(backend, path string) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return false
	}
	switch backend {
	case "Netplan":
		return strings.HasPrefix(path, "/etc/netplan/") && strings.HasSuffix(path, ".yaml")
	case "networkd":
		return strings.HasPrefix(path, "/etc/systemd/network/") && (strings.HasSuffix(path, ".network") || strings.HasSuffix(path, ".conf"))
	case "ifupdown":
		return strings.HasPrefix(path, "/etc/network/")
	}
	return false
}

func checkRouteFile(f routeGuardFile) ([]byte, error) {
	resolved, err := filepath.EvalSymlinks(f.Path)
	if err != nil || resolved != f.Path {
		return nil, errors.New("route config symlink or missing path")
	}
	st, err := os.Lstat(f.Path)
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm() != f.Mode || f.Mode&0022 != 0 || st.Size() > routeJournalMax {
		return nil, errors.New("route config changed or unsafe")
	}
	raw, err := os.ReadFile(f.Path)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(raw, f.Before) && !bytes.Equal(raw, f.After) {
		return nil, errors.New("route config changed externally")
	}
	return raw, nil
}

func routeGuardMatch(want, actual Route) bool {
	return want.Interface == actual.Interface && actual.Table == "main" && PersistentRouteEqual(want, actual)
}

func guardRouteCount(want Route, routes []Route) (int, error) {
	count := 0
	for _, actual := range routes {
		if !routeGuardMatch(want, actual) {
			continue
		}
		if actual.ReadOnly || actual.PreferredSource != "" || (actual.Protocol != "static" && actual.Protocol != "boot" && actual.Protocol != "") {
			return 0, errors.New("conflicting non-static route")
		}
		count++
	}
	if count > 1 {
		return 0, errors.New("ambiguous static route")
	}
	return count, nil
}

func (r routeGuardRecord) validate() error {
	if len(r.Token) != 36 || r.Device == "" || r.MAC == "" || len(r.Files) == 0 || len(r.Files) > 32 ||
		len(r.Change.AddAddresses)+len(r.Change.RemoveAddresses) != 0 ||
		len(r.Change.AddRoutes) > 1 || len(r.Change.RemoveRoutes) > 1 ||
		len(r.Change.AddRoutes)+len(r.Change.RemoveRoutes) == 0 {
		return errors.New("invalid durable route rollback record")
	}
	for _, f := range r.Files {
		if !allowedRouteConfig(r.Backend, f.Path) || f.Mode&0022 != 0 {
			return errors.New("unsupported durable route config")
		}
	}
	for _, route := range append(append([]Route{}, r.Change.AddRoutes...), r.Change.RemoveRoutes...) {
		if route.Interface != r.Device || route.Table != "main" || route.MetricAuto || route.ReadOnly || route.PreferredSource != "" || len(route.NextHops) > 0 {
			return errors.New("unsupported durable route identity")
		}
		if _, err := routeArgs(route); err != nil {
			return err
		}
	}
	if len(r.Change.AddRoutes) == 1 && len(r.Change.RemoveRoutes) == 1 && routeGuardMatch(r.Change.AddRoutes[0], r.Change.RemoveRoutes[0]) {
		return errors.New("no-op or ambiguous route replacement")
	}
	return nil
}

func PrepareRouteRollback(p *PersistentNetwork, change PersistentChange, token string) (bool, error) {
	// NetworkManager has a separate property model; retain its existing
	// process-local lease until its durable recovery can be verified.
	if p.Backend == "NetworkManager" {
		return false, nil
	}
	iface, err := net.InterfaceByName(p.Device)
	if err != nil {
		return false, err
	}
	r := routeGuardRecord{
		Token:   token,
		Backend: p.Backend,
		Device:  p.Device,
		MAC:     iface.HardwareAddr.String(),
		Change:  change,
	}
	for _, f := range p.files {
		if !bytes.Equal(f.before, f.after) {
			r.Files = append(r.Files, routeGuardFile{f.path, f.before, f.after, f.mode})
		}
	}
	if err = r.validate(); err != nil {
		return false, err
	}
	for _, f := range r.Files {
		raw, e := checkRouteFile(f)
		if e != nil || !bytes.Equal(raw, f.Before) {
			return false, errors.New("route config changed before journal")
		}
	}
	routes, err := Routes(context.Background(), "")
	if err != nil {
		return false, err
	}
	for _, route := range change.AddRoutes {
		n, e := guardRouteCount(route, routes)
		if e != nil || n != 0 {
			return false, errors.New("new route already exists or conflicts")
		}
	}
	for _, route := range change.RemoveRoutes {
		n, e := guardRouteCount(route, routes)
		if e != nil || n != 1 {
			return false, errors.New("old route missing or conflicts")
		}
	}
	raw, err := json.Marshal(r)
	if err != nil || len(raw) > routeJournalMax {
		return false, errors.New("route rollback record too large")
	}
	if err = privateRouteJournalDir(true); err != nil {
		return false, err
	}
	temp, err := os.CreateTemp(routeJournalDir, ".route-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(temp.Name())
	_, werr := temp.Write(raw)
	err = errors.Join(werr, temp.Sync(), temp.Close())
	if err != nil {
		return false, err
	}
	if err = os.Link(temp.Name(), filepath.Join(routeJournalDir, routeJournalName)); err != nil {
		return false, err
	}
	if err = syncRouteJournalDir(); err != nil {
		return false, err
	}
	return true, nil
}

func loadRouteJournal() (routeGuardRecord, error) {
	var r routeGuardRecord
	if err := privateRouteJournalDir(false); err != nil {
		return r, err
	}
	path := filepath.Join(routeJournalDir, routeJournalName)
	st, err := os.Lstat(path)
	if err != nil {
		return r, err
	}
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() > routeJournalMax {
		return r, errors.New("unsafe durable route journal")
	}
	fd, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return r, err
	}
	defer fd.Close()
	raw, err := io.ReadAll(io.LimitReader(fd, routeJournalMax+1))
	if err != nil {
		return r, err
	}
	if len(raw) > routeJournalMax || json.Unmarshal(raw, &r) != nil {
		return r, errors.New("invalid durable route journal")
	}
	return r, r.validate()
}

func removeRouteJournal() error {
	if err := os.Remove(filepath.Join(routeJournalDir, routeJournalName)); err != nil {
		return err
	}
	return syncRouteJournalDir()
}

func CommitRouteRollback(token string) error {
	r, err := loadRouteJournal()
	if err != nil {
		return err
	}
	if token != r.Token {
		return errors.New("route journal token mismatch")
	}
	return removeRouteJournal()
}

func PendingRouteRollback() (bool, error) {
	_, err := loadRouteJournal()
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

// An unconfirmed journal is recovered on startup, even before its old
// deadline. Recovery is idempotent after partial apply or partial rollback.
func RecoverRouteRollback(token string) error {
	r, err := loadRouteJournal()
	if os.IsNotExist(err) && token == "" {
		return nil
	}
	if err != nil {
		return err
	}
	if token != "" && token != r.Token {
		return errors.New("route journal token mismatch")
	}
	iface, err := net.InterfaceByName(r.Device)
	if err != nil || iface.HardwareAddr.String() != r.MAC {
		return errors.New("route interface identity changed or missing")
	}
	for _, f := range r.Files {
		if _, err = checkRouteFile(f); err != nil {
			return err
		}
	}
	routes, err := Routes(context.Background(), "")
	if err != nil {
		return err
	}
	for _, route := range append(append([]Route{}, r.Change.AddRoutes...), r.Change.RemoveRoutes...) {
		if _, err = guardRouteCount(route, routes); err != nil {
			return err
		}
	}
	p := &PersistentNetwork{Backend: r.Backend, Device: r.Device}
	for _, f := range r.Files {
		p.files = append(p.files, persistentFile{path: f.Path, before: f.Before, after: f.After, mode: f.Mode})
	}
	if err = p.Rollback(); err != nil {
		return err
	}
	for _, route := range r.Change.AddRoutes {
		current, e := Routes(context.Background(), "")
		if e != nil {
			return e
		}
		n, e := guardRouteCount(route, current)
		if e != nil {
			return e
		}
		if n == 1 {
			if e = ChangeRoute(route, "del"); e != nil {
				return e
			}
		}
	}
	for _, route := range r.Change.RemoveRoutes {
		current, e := Routes(context.Background(), "")
		if e != nil {
			return e
		}
		n, e := guardRouteCount(route, current)
		if e != nil {
			return e
		}
		if n == 0 {
			if e = ChangeRoute(route, "add"); e != nil {
				return e
			}
		}
	}
	routes, err = Routes(context.Background(), "")
	if err != nil {
		return err
	}
	for _, route := range r.Change.AddRoutes {
		n, e := guardRouteCount(route, routes)
		if e != nil || n != 0 {
			return errors.New("new route still present after rollback")
		}
	}
	for _, route := range r.Change.RemoveRoutes {
		n, e := guardRouteCount(route, routes)
		if e != nil || n != 1 {
			return errors.New("old route not restored")
		}
	}
	return removeRouteJournal()
}

package adminapi

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
)

var sshUpdaterDir = regexp.MustCompile(`^/run/1panel-fleet-enroll\.[A-Za-z0-9]{8}$`)

// An empty digest selects only the signed release of the currently running
// Core. Retried enrollments use their originally recorded digest.
func stageSSHRelease(ctx context.Context, digest, arch string) (fleet.ReleaseManifest, string, error) {
	cache, err := releaseCache()
	if err != nil {
		return fleet.ReleaseManifest{}, "", err
	}
	if digest == "" {
		rows, err := cache.List()
		if err != nil {
			return fleet.ReleaseManifest{}, "", err
		}
		for _, row := range rows {
			if row.Version == fleet.FleetReleaseVersion && row.Revision == fleet.ReleaseBuildRevision() {
				digest = row.SHA256
				break
			}
		}
		if digest == "" {
			return fleet.ReleaseManifest{}, "", fleet.ErrReleaseInvalid
		}
	}
	dir, err := os.MkdirTemp(cache.Dir, ".ssh-enrollment-")
	if err != nil {
		return fleet.ReleaseManifest{}, "", err
	}
	manifest, err := cache.StageEnrollmentRelease(ctx, digest, arch, dir)
	if err != nil {
		os.RemoveAll(dir)
		return manifest, "", err
	}
	return manifest, dir, nil
}

func writeSSHUpdaterArchive(output io.Writer, stage, arch string) error {
	files := []string{
		"fleet-updater-linux-" + arch, "fleet-release.pub", "SHA256SUMS", "install-updater.py",
		"fleet-updater-runner.py", "native-upgrade-snapshot.py", "native-upgrade-transaction.py",
		"fleet-updater.service", "fleet-updater.timer",
	}
	archive := tar.NewWriter(output)
	for _, name := range files {
		file, err := os.Open(filepath.Join(stage, name))
		if err != nil {
			return err
		}
		info, err := file.Stat()
		if err != nil {
			file.Close()
			return err
		}
		if err = archive.WriteHeader(&tar.Header{Name: name, Size: info.Size(), Mode: 0600}); err == nil {
			_, err = io.Copy(archive, file)
		}
		file.Close()
		if err != nil {
			return err
		}
	}
	return archive.Close()
}

func provisionSSHUpdater(target *sshTarget, stage, arch, version string) error {
	if !fleet.ValidReleaseTag(version) {
		return fleet.ErrReleaseInvalid
	}
	// The verified temporary archive is supplied by Core. Native and Fleet
	// executables must still be the exact bytes from the selected release.
	sums, err := os.ReadFile(filepath.Join(stage, "SHA256SUMS"))
	if err != nil {
		return err
	}
	native := "1panel-agent-linux-" + arch
	agent := "fleet-agent-linux-" + arch
	var nativeHash, agentHash string
	for _, line := range strings.Split(string(sums), "\n") {
		hash, name, _ := strings.Cut(line, "  ")
		switch name {
		case native:
			nativeHash = hash
		case agent:
			agentHash = hash
		}
	}
	if !receiptHashPattern.MatchString(nativeHash) || !receiptHashPattern.MatchString(agentHash) {
		return fleet.ErrReleaseInvalid
	}
	remote, _, err := runSSHCommand(target, "umask 077; mktemp -d /run/1panel-fleet-enroll.XXXXXXXX", nil)
	if err != nil || !sshUpdaterDir.MatchString(remote) {
		return errors.New("cannot create protected Updater staging directory")
	}
	defer runSSHCommand(target, "rm -rf -- "+remote, nil)

	reader, writer := io.Pipe()
	written := make(chan error, 1)
	go func() {
		err := writeSSHUpdaterArchive(writer, stage, arch)
		writer.CloseWithError(err)
		written <- err
	}()
	_, _, uploadErr := runSSHCommand(target, "set -eu; umask 077; tar -xf - -C "+remote, reader)
	reader.Close()
	if err := errors.Join(uploadErr, <-written); err != nil {
		return err
	}
	cmd := fmt.Sprintf(`set -eu; umask 077; cd %s
printf '%%s  %%s\n' %s /usr/local/bin/1panel-agent %s /usr/local/sbin/fleet-agent | sha256sum -c - >/dev/null
/usr/bin/python3 ./install-updater.py --stage %s --role agent --base-dir /opt --current-version %s --public-key %s/fleet-release.pub --confirm-trusted-stage --defer-timer --apply
systemctl restart fleet-agent.service
systemctl is-active --quiet fleet-agent.service
systemctl enable --now fleet-updater.timer
systemctl is-active --quiet fleet-updater.timer`, remote, nativeHash, agentHash, remote, version, remote)
	_, _, err = runSSHCommand(target, cmd, nil)
	return err
}

//go:build linux

package fleet

import (
	"context"
	"crypto/sha256"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// StageEnrollmentRelease stages the components needed to enroll a fresh node
// and provision its independent Updater. The caller owns the private directory.
func (c ReleaseCache) StageEnrollmentRelease(ctx context.Context, digest, arch, dir string) (ReleaseManifest, error) {
	if (arch != "amd64" && arch != "arm64") || checkCADirectory(dir) != nil {
		return ReleaseManifest{}, ErrReleaseInvalid
	}
	manifest, _, archive, err := c.OpenVerifiedBundle(ctx, digest)
	if err != nil {
		return manifest, err
	}
	defer archive.Close()

	names := []string{
		"1panel-agent-linux-" + arch, "fleet-agent-linux-" + arch, "fleet-updater-linux-" + arch,
		"install-updater.py", "fleet-updater-runner.py", "native-upgrade-snapshot.py",
		"native-upgrade-transaction.py", "fleet-updater.service", "fleet-updater.timer",
	}
	files := make([]*os.File, 0, len(names))
	hashes := make([]hash.Hash, 0, len(names))
	defer func() {
		for _, file := range files {
			file.Close()
		}
	}()
	outputs := make(map[string]io.Writer, len(names))
	for _, name := range names {
		file, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return manifest, err
		}
		files = append(files, file)
		hash := sha256.New()
		hashes = append(hashes, hash)
		outputs[name] = io.MultiWriter(file, hash)
	}
	items, err := scanReleaseArchive(ctx, archive, outputs)
	if err != nil || ValidateReleaseAgents(manifest, items) != nil {
		return manifest, ErrReleaseInvalid
	}
	var sums strings.Builder
	for i, file := range files {
		info, err := file.Stat()
		if err != nil || info.Size() == 0 {
			return manifest, ErrReleaseInvalid
		}
		if err := file.Close(); err != nil {
			return manifest, err
		}
		fmt.Fprintf(&sums, "%x  %s\n", hashes[i].Sum(nil), names[i])
	}
	if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(sums.String()), 0600); err != nil {
		return manifest, err
	}
	return manifest, os.WriteFile(filepath.Join(dir, "fleet-release.pub"), c.PublicKey, 0600)
}

package fleet

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"path"
	"strings"
)

// RemoteDurableFileCopy uses a stable native upload ID and a persisted source
// digest. Only non-overwriting, non-empty copies qualify. After interruption,
// every skipped complete chunk is compared against the original source bytes.
// Missing staging data is safely retransmitted, never treated as acknowledged.
func RemoteDurableFileCopy(
	ctx context.Context,
	src *http.Client,
	srcEP AgentEndpoint,
	dst *http.Client,
	dstEP AgentEndpoint,
	actor, source, dir, uploadID string,
	size int64,
	expectedDigest string,
	checkpoint func(string) error,
	progress FileCopyProgress,
) (FileCopyResult, error) {
	var out FileCopyResult
	if !strings.HasPrefix(source, "/") || path.Clean(source) != source || source == "/" ||
		!strings.HasPrefix(dir, "/") || path.Clean(dir) != dir || dir == "/" ||
		size <= 0 || size > maxFleetFileCopySize || len(uploadID) != 32 || checkpoint == nil {
		return out, ErrPeerDenied
	}
	if _, err := hex.DecodeString(uploadID); err != nil {
		return out, ErrPeerDenied
	}
	name := path.Base(source)
	if strings.ContainsAny(name, "/\\") || name == "." || name == ".." || strings.HasPrefix(name, ".1panel-upload-") {
		return out, ErrPeerDenied
	}
	// Obtain a complete digest before any destination mutation. A resumed
	// job must still refer to exactly the same bytes, not merely the same path.
	sourceSize, digest, err := verifyDestinationFile(ctx, src, srcEP, actor, source, size)
	if err != nil || sourceSize != size {
		return out, errors.New("source digest unavailable")
	}
	resuming := expectedDigest != ""
	if resuming && digest != expectedDigest {
		return out, errors.New("source file changed since initial transfer")
	}
	if err = checkpoint(digest); err != nil {
		return out, err
	}
	target := path.Join(dir, name)
	stage := path.Join(dir, ".1panel-upload-"+uploadID+".part")
	entries, err := remoteFileStat(ctx, dst, dstEP, actor, []string{dir, target, stage})
	if err != nil {
		return out, err
	}
	if info, ok := entries[dir]; !ok || !info.IsDir {
		return out, ErrFileCopyDestination
	}
	if info, ok := entries[target]; ok {
		if !resuming || info.IsDir || info.Size != size {
			return out, ErrFileCopyConflict
		}
		n, d, e := verifyDestinationFile(ctx, dst, dstEP, actor, target, size)
		if e != nil || n != size || d != digest {
			return out, ErrFileCopyConflict
		}
		if progress != nil {
			if err = progress(size, size); err != nil {
				return out, err
			}
		}
		return FileCopyResult{FileName: name, Size: size, SHA256: digest}, nil
	}
	var stageSize int64
	if info, ok := entries[stage]; ok {
		if !resuming || info.IsDir || info.Size < 0 || info.Size > size {
			return out, ErrFileCopyConflict
		}
		stageSize = info.Size
	}
	// Pin the native range reads to the observed modification time when supplied.
	probe, err := fileRequest(ctx, src, srcEP, actor, http.MethodGet, "/api/v2/files/download?"+url.Values{"path": []string{source}}.Encode(), nil)
	if err != nil {
		return out, err
	}
	modified := probe.Header.Get("Last-Modified")
	status, length := probe.StatusCode, probe.ContentLength
	probe.Body.Close()
	if status != http.StatusOK || length != size {
		return out, errors.New("source file changed")
	}
	if progress != nil {
		if err = progress(size, 0); err != nil {
			return out, err
		}
	}
	h := sha256.New()
	count := int((size + fleetFileChunkSize - 1) / fleetFileChunkSize)
	for index, offset := 0, int64(0); offset < size; index++ {
		end := min(offset+fleetFileChunkSize-1, size-1)
		var data []byte
		for attempt := 0; attempt < fleetFileChunkRetries; attempt++ {
			data, err = getSourceChunk(ctx, src, srcEP, actor, source, modified, offset, end, size)
			if err == nil {
				break
			}
		}
		if err != nil {
			return out, err
		}
		_, _ = h.Write(data)
		last := end+1 == size
		// Never publish the final native chunk when the source has changed
		// between the initial hash and the range reads.
		if last && hex.EncodeToString(h.Sum(nil)) != digest {
			return out, errors.New("source checksum changed during transfer")
		}
		skip := false
		if resuming && !last && end < stageSize {
			previous, e := getSourceChunk(ctx, dst, dstEP, actor, stage, "", offset, end, stageSize)
			skip = e == nil && bytes.Equal(previous, data)
		}
		if !skip {
			if err = uploadFileChunk(ctx, dst, dstEP, actor, uploadID, name, dir, false, index, count, size, offset, data); err != nil {
				return out, err
			}
		}
		offset = end + 1
		if progress != nil {
			if err = progress(size, offset); err != nil {
				return out, err
			}
		}
	}
	n, d, err := verifyDestinationFile(ctx, dst, dstEP, actor, target, size)
	if err != nil || n != size || d != digest {
		return out, errors.New("destination checksum mismatch")
	}
	return FileCopyResult{FileName: name, Size: size, SHA256: digest}, nil
}

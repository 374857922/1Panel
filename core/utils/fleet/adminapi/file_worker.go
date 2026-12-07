package adminapi

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/1Panel-dev/1Panel/core/utils/fleet"
	"github.com/1Panel-dev/1Panel/core/utils/fleet/registry"
)

// RunFileWorker claims durable queued copies one at a time. Browser
// disconnects do not cancel the worker; Core shutdown cancels in-flight I/O.
func (a API) RunFileWorker(ctx context.Context, report func(error)) {
	if a.Store == nil {
		return
	}
	for ctx.Err() == nil {
		err := func()error{
			release,e:=enterFleetWork();if e!=nil{return e};defer release()
			if e=a.Store.ExpireFileJobs(ctx);e!=nil{return e}
			job,e:=a.Store.ClaimFileJob(ctx);if e!=nil{return e}
			return a.executeFileJob(ctx,job)
		}()
		if err != nil && !errors.Is(err, registry.ErrNotFound) && !errors.Is(err,registry.ErrStateConflict) && ctx.Err() == nil && report != nil {
			report(err)
		}
		timer := time.NewTimer(3 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (a API) executeFileJob(parent context.Context, job registry.FileJob) (resultErr error) {
	state, digest := "rejected", ""
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
		defer cancel()
		resultErr = errors.Join(resultErr, a.Store.FinishFileJob(ctx, job.ID, state, digest))
	}()
	ctx, cancel := context.WithTimeout(parent, registry.FileJobRunLimit)
	defer cancel()
	src, _, err := a.eligibleNode(ctx, job.SourceNodeID, "panel-proxy")
	if err != nil || src.ProbeGeneration != job.SourceGeneration {
		return fmt.Errorf("file job %s: source node unavailable or generation changed", job.ID)
	}
	dst, _, err := a.eligibleNode(ctx, job.DestinationNodeID, "panel-proxy")
	if err != nil || dst.ProbeGeneration != job.DestinationGeneration {
		return fmt.Errorf("file job %s: destination node unavailable or generation changed", job.ID)
	}
	srcClient, srcEndpoint, err := a.clientForNode(ctx, src)
	if err != nil {
		return fmt.Errorf("file job %s: source client unavailable", job.ID)
	}
	defer srcClient.CloseIdleConnections()
	dstClient, dstEndpoint, err := a.clientForNode(ctx, dst)
	if err != nil {
		return fmt.Errorf("file job %s: destination client unavailable", job.ID)
	}
	defer dstClient.CloseIdleConnections()
	watch, stop := srcClient.watch(ctx, dstClient)
	defer stop()
	if !job.Overwrite && job.Size > 0 {
		state = "unknown"
		copied, err := fleet.RemoteDurableFileCopy(
			watch,
			srcClient.Client,
			srcEndpoint,
			dstClient.Client,
			dstEndpoint,
			job.Actor,
			job.SourcePath,
			job.DestinationDir,
			strings.ReplaceAll(job.ID, "-", ""),
			job.Size,
			job.SourceSHA256,
			func(hash string) error {
				return a.Store.RecordFileSourceDigest(watch, job.ID, hash)
			},
			func(total, ack int64) error {
				return a.Store.RecordFileProgress(watch, job.SourceOperationID, job.DestinationOperationID, total, ack)
			},
		)
		if err != nil {
			return fmt.Errorf("file job %s: durable transfer failed: %w", job.ID, err)
		}
		state, digest = "confirmed", copied.SHA256
		return nil
	}
	check, done := context.WithTimeout(watch, 20*time.Second)
	preview, err := fleet.CheckRemoteFileCopy(
		check,
		srcClient.Client,
		srcEndpoint,
		dstClient.Client,
		dstEndpoint,
		job.Actor,
		job.SourcePath,
		job.DestinationDir,
		job.Overwrite,
	)
	done()
	if err != nil || preview.Size != job.Size {
		return fmt.Errorf("file job %s: preflight validation failed", job.ID)
	}
	state = "unknown"
	copied, err := fleet.RemoteFileCopyWithProgress(
		watch,
		srcClient.Client,
		srcEndpoint,
		dstClient.Client,
		dstEndpoint,
		job.Actor,
		job.SourcePath,
		job.DestinationDir,
		job.Overwrite,
		func(total, ack int64) error {
			return a.Store.RecordFileProgress(watch, job.SourceOperationID, job.DestinationOperationID, total, ack)
		},
	)
	if err != nil {
		return fmt.Errorf("file job %s: transfer failed: %w", job.ID, err)
	}
	state, digest = "confirmed", copied.SHA256
	return nil
}

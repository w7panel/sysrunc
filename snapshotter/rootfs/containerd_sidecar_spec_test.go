package rootfs

import (
	"errors"
	"testing"

	containerdclient "github.com/containerd/containerd/v2/client"
	runtimespec "github.com/opencontainers/runtime-spec/specs-go"
)

func TestActiveSidecarSpecAfterNestedK3sRestart(t *testing.T) {
	stale := &runtimespec.Spec{Hostname: "stale"}
	current := &runtimespec.Spec{Hostname: "current"}
	spec, err := activeSidecarSpec([]sidecarSpecCandidate{
		{spec: stale, status: containerdclient.Stopped},
		{spec: current, status: containerdclient.Running},
	})
	if err != nil || spec != current {
		t.Fatalf("expected running sidecar spec, got %p, %v", spec, err)
	}

	_, err = activeSidecarSpec([]sidecarSpecCandidate{{spec: stale, status: containerdclient.Stopped}})
	if !errors.Is(err, ErrSidecarSpecUnavailable) {
		t.Fatalf("expected unavailable without a running sidecar, got %v", err)
	}

	_, err = activeSidecarSpec([]sidecarSpecCandidate{
		{spec: current, status: containerdclient.Running},
		{spec: &runtimespec.Spec{}, status: containerdclient.Running},
	})
	if !errors.Is(err, ErrSidecarSpecAmbiguous) {
		t.Fatalf("expected ambiguous for two running sidecars, got %v", err)
	}
}

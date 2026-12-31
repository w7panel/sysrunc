package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/w7panel/sysrunc/fs/internal/state"
)

func TestDetachCrashedHostMountsRejectsUncheckpointedData(t *testing.T) {
	root := t.TempDir()
	known := filepath.Join(root, "known")
	if err := os.Mkdir(known, 0700); err != nil {
		t.Fatal(err)
	}
	if err := detachCrashedHostMounts(root, &state.RestartState{Containers: []state.RestartContainer{{ID: "known"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(known); !os.IsNotExist(err) {
		t.Fatalf("checkpointed empty mountpoint remains: %v", err)
	}
	other := filepath.Join(root, "other")
	if err := os.Mkdir(other, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "data"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := detachCrashedHostMounts(root, &state.RestartState{}); err == nil {
		t.Fatal("accepted uncheckpointed data")
	}
	if data, err := os.ReadFile(filepath.Join(other, "data")); err != nil || string(data) != "keep" {
		t.Fatalf("uncheckpointed data changed: %q, %v", data, err)
	}
}

func TestDetachCrashedHostMountsValidatesBeforeRemovingKnownPaths(t *testing.T) {
	root := t.TempDir()
	known := filepath.Join(root, "known")
	if err := os.Mkdir(known, 0700); err != nil {
		t.Fatal(err)
	}
	unknown := filepath.Join(root, "unknown")
	if err := os.Mkdir(unknown, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unknown, "data"), []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	checkpoint := &state.RestartState{Containers: []state.RestartContainer{{ID: "known"}}}
	if err := detachCrashedHostMounts(root, checkpoint); err == nil {
		t.Fatal("accepted uncheckpointed data")
	}
	if _, err := os.Stat(known); err != nil {
		t.Fatalf("removed a known path before rejecting unknown data: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(unknown, "data")); err != nil || string(data) != "preserve" {
		t.Fatalf("unknown data changed: %q, %v", data, err)
	}
}

func TestCheckpointProcessIdentity(t *testing.T) {
	pid := uint32(os.Getpid())
	start, err := state.ProcessStartTime(pid)
	if err != nil {
		t.Fatal(err)
	}
	checkpoint := &state.RestartState{Containers: []state.RestartContainer{{PID: pid, StartTime: start}}}
	if live, err := hasLiveCheckpointContainers(checkpoint); err != nil || !live {
		t.Fatalf("current process not recognized: live=%t err=%v", live, err)
	}
	checkpoint.Containers[0].StartTime++
	if live, err := hasLiveCheckpointContainers(checkpoint); err != nil || live {
		t.Fatalf("reused PID accepted: live=%t err=%v", live, err)
	}
}

func TestDiscardStaleBrokerCheckpoint(t *testing.T) {
	stale := &state.RestartState{BootID: "previous-ckm-boot", Containers: []state.RestartContainer{{PID: ^uint32(0), StartTime: 1}}}
	if discard, err := discardStaleBrokerCheckpoint(stale, "current-ckm-boot", 0); err != nil || !discard {
		t.Fatalf("dead checkpoint: discard=%t err=%v", discard, err)
	}
	if discard, err := discardStaleBrokerCheckpoint(stale, "current-ckm-boot", 1); err == nil || discard {
		t.Fatalf("retained listener discarded: discard=%t err=%v", discard, err)
	}
	if discard, err := discardStaleBrokerCheckpoint(stale, stale.BootID, 0); err != nil || discard {
		t.Fatalf("same-boot checkpoint discarded: discard=%t err=%v", discard, err)
	}
	start, err := state.ProcessStartTime(uint32(os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}
	stale.Containers[0] = state.RestartContainer{PID: uint32(os.Getpid()), StartTime: start}
	if discard, err := discardStaleBrokerCheckpoint(stale, "current-ckm-boot", 0); err == nil || discard {
		t.Fatalf("live checkpoint discarded: discard=%t err=%v", discard, err)
	}
}

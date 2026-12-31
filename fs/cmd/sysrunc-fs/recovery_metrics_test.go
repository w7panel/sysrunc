package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/w7panel/sysrunc/fs/internal/seccomp"
)

func TestRecoveryMetricsIncludeSeccompQueue(t *testing.T) {
	r := &recoveryRunner{notifMetrics: func() seccomp.NotificationMetrics {
		return seccomp.NotificationMetrics{Waiting: 2, InFlight: 128, MaxWaiting: 5, Scheduled: 9, WaitNanos: uint64(2 * time.Second), MaxWaitNanos: uint64(500 * time.Millisecond),
			SysinfoPassthrough: 17, SysinfoWorkerCalls: 3, SysinfoCache: seccomp.SysinfoCacheMetrics{Hits: 9, Misses: 3, Bypasses: 1, Entries: 2}}
	}}
	var out bytes.Buffer
	r.writeMetrics(&out)
	for _, line := range []string{
		"sysrunc_fs_seccomp_notification_waiting 2\n",
		"sysrunc_fs_seccomp_notification_in_flight 128\n",
		"sysrunc_fs_seccomp_notification_slot_wait_seconds_count 9\n",
		"sysrunc_fs_seccomp_notification_slot_wait_seconds_max 0.500000000\n",
		"sysrunc_fs_view_cache_hits_total ",
		"sysrunc_fs_sysinfo_passthrough_total 17\n",
		"sysrunc_fs_sysinfo_worker_requests_total 3\n",
		"sysrunc_fs_sysinfo_cache_hits_total 9\n",
		"sysrunc_fs_sysinfo_cache_misses_total 3\n",
		"sysrunc_fs_sysinfo_cache_bypasses_total 1\n",
		"sysrunc_fs_sysinfo_cache_entries 2\n",
	} {
		if !strings.Contains(out.String(), line) {
			t.Fatalf("missing metric %q in %s", line, out.String())
		}
	}
}

func TestRecoveryMetricsIncludeNotificationOriginsWhenEnabled(t *testing.T) {
	r := &recoveryRunner{notifMetrics: func() seccomp.NotificationMetrics {
		return seccomp.NotificationMetrics{OriginEnabled: true, OriginCounts: [4]uint64{3, 7, 2, 1}}
	}}
	var out bytes.Buffer
	r.writeMetrics(&out)
	for _, line := range []string{
		"sysrunc_fs_seccomp_notification_origin_total{origin=\"outer\"} 3\n",
		"sysrunc_fs_seccomp_notification_origin_total{origin=\"inner_pod\"} 7\n",
		"sysrunc_fs_seccomp_notification_origin_total{origin=\"nested_other\"} 2\n",
		"sysrunc_fs_seccomp_notification_origin_total{origin=\"unknown\"} 1\n",
	} {
		if !strings.Contains(out.String(), line) {
			t.Fatalf("missing metric %q in %s", line, out.String())
		}
	}
}

func TestRecoveryMetricsDoNotWaitForMountRepair(t *testing.T) {
	r := &recoveryRunner{attempts: 1}
	r.repairMu.Lock()
	defer r.repairMu.Unlock()
	done := make(chan struct{})
	go func() {
		var out bytes.Buffer
		r.writeMetrics(&out)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("metrics blocked by mount repair")
	}
}

func TestRecoveryMetricsSocket(t *testing.T) {
	path := filepath.Join(t.TempDir(), "metrics.sock")
	r := &recoveryRunner{attempts: 3, succeeded: 2, failed: 1, stopped: 1, faultEvents: 4, frequentFaults: 1, fallbackScanDuration: 3 * time.Second, fallbackScanCount: 2, fallbackScanCandidates: 7}
	for _, elapsed := range []time.Duration{5 * time.Millisecond, 200 * time.Millisecond, 1200 * time.Millisecond} {
		r.observeDuration(elapsed)
	}
	stop, err := r.serveMetrics(path)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
		return net.Dial("unix", path)
	}}}
	resp, err := client.Get("http://unix/metrics")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"sysrunc_fs_recovery_attempts_total 3\n",
		"sysrunc_fs_recovery_successes_total 2\n",
		"sysrunc_fs_recovery_failures_total 1\n",
		"sysrunc_fs_recovery_stopped_tasks_total 1\n",
		"sysrunc_fs_recovery_fault_events_total 4\n",
		"sysrunc_fs_recovery_frequent_fault_processes_total 1\n",
		"# TYPE sysrunc_fs_recovery_duration_seconds histogram\n",
		"sysrunc_fs_recovery_duration_seconds_bucket{le=\"0.25\"} 2\n",
		"sysrunc_fs_recovery_duration_seconds_bucket{le=\"+Inf\"} 3\n",
		"sysrunc_fs_recovery_duration_seconds_sum 1.405000000\n",
		"sysrunc_fs_recovery_duration_seconds_count 3\n",
		"sysrunc_fs_fallback_scan_duration_seconds_sum 3.000000000\n",
		"sysrunc_fs_fallback_scan_duration_seconds_count 2\n",
		"sysrunc_fs_fallback_scan_candidates 7\n",
	} {
		if !strings.Contains(string(body), line) {
			t.Fatalf("missing %q in %q", line, body)
		}
	}
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/plain; version=0.0.4" {
		t.Fatalf("status=%d content-type=%q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	stop()
	if _, err := net.Dial("unix", path); err == nil {
		t.Fatal("metrics socket survived shutdown")
	}
}

func TestRecoveryMetricsTextfile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "metrics", "sysrunc-fs.prom")
	r := &recoveryRunner{attempts: 1}
	if err := r.writeMetricsTextfile(path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0644 {
		t.Fatalf("textfile mode = %o", info.Mode().Perm())
	}
	dir, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if dir.Mode().Perm() != 0755 {
		t.Fatalf("metrics directory mode = %o", dir.Mode().Perm())
	}
	r.attempts = 2
	if err := r.writeMetricsTextfile(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "sysrunc_fs_recovery_attempts_total 2\n") {
		t.Fatalf("stale textfile: %s", data)
	}
}

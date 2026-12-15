package main

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
)

func TestRecoveryRetriesPolicyRefreshAfterMountReplacement(t *testing.T) {
	r := &recoveryRunner{}
	failed := errors.New("mountinfo temporarily unavailable")
	if err := r.refreshMountPolicy("container", []string{"/proc/meminfo"}, func(string, []string) error {
		return failed
	}); !errors.Is(err, failed) {
		t.Fatalf("first refresh error = %v, want %v", err, failed)
	}

	var refreshed []string
	if err := r.refreshMountPolicy("container", nil, func(_ string, paths []string) error {
		refreshed = append([]string(nil), paths...)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(refreshed, []string{"/proc/meminfo"}) {
		t.Fatalf("retried paths = %v", refreshed)
	}
	if len(r.pendingMounts) != 0 {
		t.Fatalf("completed refresh still pending: %v", r.pendingMounts)
	}
}

func TestRecoveryPolicyRefreshAcrossContainers(t *testing.T) {
	r := &recoveryRunner{}
	retry := errors.New("retry")
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("container-%d", i)
			path := fmt.Sprintf("/proc/%d", i)
			if err := r.refreshMountPolicy(id, []string{path}, func(string, []string) error { return retry }); !errors.Is(err, retry) {
				t.Errorf("%s first refresh: %v", id, err)
				return
			}
			if err := r.refreshMountPolicy(id, nil, func(_ string, paths []string) error {
				if !reflect.DeepEqual(paths, []string{path}) {
					t.Errorf("%s retried paths = %v", id, paths)
				}
				return nil
			}); err != nil {
				t.Errorf("%s retry: %v", id, err)
			}
		}(i)
	}
	wg.Wait()
	if len(r.pendingMounts) != 0 {
		t.Fatalf("completed refreshes still pending: %v", r.pendingMounts)
	}
}

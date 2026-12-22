package seccomp

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestReceiveListenerHandoffs(t *testing.T) {
	for _, tc := range []struct {
		name, payload, id string
		pid               int32
		legacy            bool
	}{
		{"sysrunc", `{"pid":123,"cntrId":"container-a"}`, "container-a", 123, true},
		{"oci", `{"ociVersion":"1.2.0","fds":["seccompFd"],"pid":123,"state":{"id":"container-b","status":"creating","pid":123}}`, "container-b", 123, false},
		{"crun-exec", `{"ociVersion":"1.0.2","fds":["seccompFd"],"pid":0,"state":{"id":"container-c","status":"running","pid":0}}`, "container-c", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "listener.sock")
			listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			client, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			server, err := listener.AcceptUnix()
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			file, err := os.CreateTemp(t.TempDir(), "fd")
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			if _, _, err := client.WriteMsgUnix([]byte(tc.payload), unix.UnixRights(int(file.Fd())), nil); err != nil {
				t.Fatal(err)
			}
			pid, id, fd, legacy, err := receiveListener(server)
			if err != nil {
				t.Fatal(err)
			}
			defer unix.Close(int(fd))
			if pid != tc.pid || id != tc.id || legacy != tc.legacy {
				t.Fatalf("handoff = (%d, %q, %t), want (%d, %q, %t)", pid, id, legacy, tc.pid, tc.id, tc.legacy)
			}
		})
	}
}

func TestReceiveListenerClosesTruncatedRights(t *testing.T) {
	path := filepath.Join(t.TempDir(), "truncated.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	client, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := listener.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	file, err := os.CreateTemp(t.TempDir(), "rights")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	fds := make([]int, 8)
	for i := range fds {
		fds[i] = int(file.Fd())
	}
	if _, _, err := client.WriteMsgUnix([]byte(`{"pid":123,"cntrId":"truncated"}`), unix.UnixRights(fds...), nil); err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err := receiveListener(server); err == nil || !strings.Contains(err.Error(), "truncated") {
		t.Fatalf("receiveListener = %v, want truncation error", err)
	}
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	copies := 0
	for _, entry := range entries {
		if target, _ := os.Readlink(filepath.Join("/proc/self/fd", entry.Name())); target == file.Name() {
			copies++
		}
	}
	if copies != 1 {
		t.Fatalf("截断交接后文件 FD 数量 = %d，期望仅保留发送端的 1 个", copies)
	}
}

package seccomp

import (
	"net"
	"os"
	"path/filepath"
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

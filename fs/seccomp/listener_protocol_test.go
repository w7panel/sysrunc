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
		legacy            bool
	}{
		{"sysrunc", `{"pid":123,"cntrId":"container-a"}`, "container-a", true},
		{"oci", `{"ociVersion":"1.2.0","fds":["seccompFd"],"pid":123,"state":{"id":"container-b","status":"creating","pid":123}}`, "container-b", false},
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
			if pid != 123 || id != tc.id || legacy != tc.legacy {
				t.Fatalf("handoff = (%d, %q, %t), want (123, %q, %t)", pid, id, legacy, tc.id, tc.legacy)
			}
		})
	}
}

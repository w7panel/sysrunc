package sysruncFsGrpc

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestUnixPeerUID(t *testing.T) {
	listener, err := net.Listen("unix", filepath.Join(t.TempDir(), "peer.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	client, err := net.Dial("unix", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	uid, err := unixPeerUID(server)
	if err != nil || uid != uint32(os.Geteuid()) {
		t.Fatalf("peer UID = %d, want %d: %v", uid, os.Geteuid(), err)
	}
}

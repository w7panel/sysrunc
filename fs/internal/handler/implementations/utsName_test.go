package implementations

import (
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestReadUTSNameAt(t *testing.T) {
	value := []byte("pod-name\n")
	buf := make([]byte, 4)
	if n, err := readUTSNameAt(value, 4, buf); err != nil || n != 4 || string(buf) != "name" {
		t.Fatalf("offset read = %q, %d, %v", buf, n, err)
	}
	if n, err := readUTSNameAt(value, int64(len(value)), buf); n != 0 || err != io.EOF {
		t.Fatalf("EOF read = %d, %v", n, err)
	}
	if _, err := readUTSNameAt(value, -1, buf); err == nil {
		t.Fatal("negative offset accepted")
	}
}

func TestReadUTSNameForPID(t *testing.T) {
	value := os.Getenv("SYSRUNC_UTS_TEST_PID")
	if value == "" {
		t.Skip("set SYSRUNC_UTS_TEST_PID to a live tracee in a different UTS namespace")
	}
	pid, err := strconv.ParseUint(value, 10, 32)
	if err != nil {
		t.Fatal(err)
	}
	data, err := readUTSNameForPID(uint32(pid), "hostname")
	if err != nil {
		t.Fatal(err)
	}
	if want := os.Getenv("SYSRUNC_UTS_TEST_HOSTNAME"); want != "" && string(data) != want+"\n" {
		t.Fatalf("hostname = %q, want %q", data, want+"\n")
	}
	if !strings.HasSuffix(string(data), "\n") {
		t.Fatalf("hostname lacks newline: %q", data)
	}
	if _, err := readUTSNameForPID(uint32(pid), "domainname"); err != nil {
		t.Fatalf("domainname: %v", err)
	}
}

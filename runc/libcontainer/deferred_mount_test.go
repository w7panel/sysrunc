package libcontainer

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"reflect"
	"testing"

	"github.com/w7panel/sysrunc/runc/libcontainer/configs"
	"github.com/w7panel/sysrunc/runc/libcontainer/utils"
	"golang.org/x/sys/unix"
)

func TestDeferredMountSourcesSelectsOnlySysruncBindings(t *testing.T) {
	c := &linuxContainer{id: "c1", config: &configs.Config{
		Labels:     []string{"sysrunc.io/fs=true"},
		Namespaces: configs.Namespaces{{Type: configs.NEWUSER}, {Type: configs.NEWNS}},
		Mounts: []*configs.Mount{
			{Device: "bind", Source: "/other/file", Destination: "/opt/file", Flags: unix.MS_BIND},
			{Device: "bind", Source: "/var/lib/sysruncfs/c1/proc/cpuinfo", Destination: "/proc/cpuinfo", Flags: unix.MS_BIND},
			{Device: "bind", Source: "/var/lib/sysruncfs/c1/sys/kernel", Destination: "/sys/kernel", Flags: unix.MS_BIND},
		},
	}}
	if got := c.deferredMountSources(); !reflect.DeepEqual(got, []int{1, 2}) {
		t.Fatalf("deferred mount indices = %v", got)
	}
	bootstrap, err := c.bootstrapData(0, nil, initStandard)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := io.ReadAll(bootstrap)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(encoded, []byte("deferred:/var/lib/sysruncfs/c1/proc/cpuinfo")) ||
		!bytes.Contains(encoded, []byte("deferred:/var/lib/sysruncfs/c1/sys/kernel")) ||
		!bytes.Contains(encoded, []byte("/other/file")) {
		t.Fatal("bootstrap mount-source list lost deferred or ordinary sources")
	}
	c.config.Namespaces = configs.Namespaces{{Type: configs.NEWNS}}
	if got := c.deferredMountSources(); !reflect.DeepEqual(got, []int{1, 2}) {
		t.Fatalf("deferred mount indices without userns = %v", got)
	}
	c.config.Labels = nil
	if got := c.deferredMountSources(); len(got) != 0 {
		t.Fatalf("unannotated container deferred mounts: %v", got)
	}
}

func TestReceiveDeferredMountSourcesBeforeConfig(t *testing.T) {
	sockets, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	parent := os.NewFile(uintptr(sockets[0]), "parent")
	child := os.NewFile(uintptr(sockets[1]), "child")
	defer parent.Close()
	defer child.Close()

	source, err := os.CreateTemp(t.TempDir(), "source")
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	source2, err := os.CreateTemp(t.TempDir(), "source2")
	if err != nil {
		t.Fatal(err)
	}
	defer source2.Close()
	placeholder, err := unix.Open("/dev/null", unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	placeholder2, err := unix.Open("/dev/null", unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	fds := []int{-1, placeholder, placeholder2}
	if err := utils.SendFd(parent, source.Name(), source.Fd()); err != nil {
		t.Fatal(err)
	}
	if err := utils.SendFd(parent, source2.Name(), source2.Fd()); err != nil {
		t.Fatal(err)
	}
	if err := receiveDeferredMountSources(child, fds, "[1,2]"); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fds[1])
	defer unix.Close(fds[2])
	for i, src := range []*os.File{source, source2} {
		var want, got unix.Stat_t
		if err := unix.Fstat(int(src.Fd()), &want); err != nil {
			t.Fatal(err)
		}
		if err := unix.Fstat(fds[i+1], &got); err != nil {
			t.Fatal(err)
		}
		if got.Ino != want.Ino || got.Dev != want.Dev {
			t.Fatalf("received fd %d is not the source: got %d:%d, want %d:%d", i, got.Dev, got.Ino, want.Dev, want.Ino)
		}
	}
	if _, err := io.WriteString(parent, "{\"ready\":true}\n"); err != nil {
		t.Fatal(err)
	}
	var config struct {
		Ready bool `json:"ready"`
	}
	if err := json.NewDecoder(child).Decode(&config); err != nil || !config.Ready {
		t.Fatalf("config stream after fd handoff: %+v, %v", config, err)
	}
}

func TestReceiveDeferredMountSourcesRejectsBadIndices(t *testing.T) {
	if err := receiveDeferredMountSources(nil, []int{3}, "[0,0]"); err == nil {
		t.Fatal("duplicate deferred mount index accepted")
	}
}

func TestSendDeferredMountSourcesRejectsNonFuseSource(t *testing.T) {
	source, err := os.CreateTemp(t.TempDir(), "source")
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	p := &initProcess{
		config:         &initConfig{Config: &configs.Config{Mounts: []*configs.Mount{{Source: source.Name()}}}},
		deferredMounts: []int{0},
	}
	if err := p.sendDeferredMountSources(); err == nil {
		t.Fatal("non-FUSE source was sent as a sysrunc mount")
	}
}

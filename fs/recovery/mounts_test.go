package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"bazil.org/fuse"
	"bazil.org/fuse/fs"
	"github.com/moby/sys/mountinfo"
	sysfuse "github.com/w7panel/sysrunc/fs/fuse"
	"golang.org/x/sys/unix"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == MountHelperArg {
		if err := RunMountHelper(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestMountPlanWhitelistAndAttributes(t *testing.T) {
	input := `10 1 0:21 /proc/meminfo /proc/meminfo ro,nosuid,nodev,noexec,relatime - fuse sysruncfs rw
11 1 0:22 / /unrelated rw - fuse sysruncfs rw
12 1 0:21 / /wrong-source rw - fuse other rw
13 1 0:21 / /wrong-type rw - ext4 sysruncfs rw
`
	plan, err := mountPlan(strings.NewReader(input), []Device{{0, 21}})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan) != 1 || plan[0].ID != 10 || plan[0].Attributes != unix.MOUNT_ATTR_RDONLY|unix.MOUNT_ATTR_NOSUID|unix.MOUNT_ATTR_NODEV|unix.MOUNT_ATTR_NOEXEC || plan[0].Propagation != unix.MS_PRIVATE {
		t.Fatalf("wrong plan: %+v", plan)
	}
	for _, option := range []string{"shared:2", "master:3", "propagate_from:4"} {
		line := strings.Replace(strings.Split(input, "\n")[0], " - ", " "+option+" - ", 1)
		if plan, err := mountPlan(strings.NewReader(line), []Device{{0, 21}}); err != nil || len(plan) != 1 {
			t.Fatal("rejected target propagation", option, err)
		}
	}
	sharedParent := "1 0 0:1 / /proc rw shared:2 - proc proc rw\n" + input
	if plan, err := mountPlan(strings.NewReader(sharedParent), []Device{{0, 21}}); err != nil || len(plan) != 1 || plan[0].SharedParentID != 1 || plan[0].SharedParentTarget != "/proc" {
		t.Fatal("proc parent not staged for slave conversion", plan, err)
	}
	sharedOther := "1 0 0:1 / /other rw shared:2 - tmpfs tmpfs rw\n" + input
	if _, err := mountPlan(strings.NewReader(sharedOther), []Device{{0, 21}}); !errors.Is(err, ErrUnsupportedPropagation) {
		t.Fatal("accepted unrelated shared parent", err)
	}
	for _, tc := range []struct{ parent, target string }{
		{"/proc/sys/kernel", "/proc/sys/kernel/domainname"},
		{"/sys/kernel", "/sys/kernel/debug"},
	} {
		mounts := fmt.Sprintf("1 0 0:1 / %s rw shared:2 - tmpfs tmpfs rw\n10 1 0:21 /value %s rw - fuse sysruncfs rw\n", tc.parent, tc.target)
		plan, err := mountPlan(strings.NewReader(mounts), []Device{{0, 21}})
		if err != nil || len(plan) != 1 || plan[0].SharedParentTarget != tc.parent {
			t.Fatalf("nested shared parent %s: plan=%v err=%v", tc.parent, plan, err)
		}
	}
	nested := input + "14 10 0:33 / /proc/meminfo/child rw - tmpfs tmpfs rw\n"
	if plan, err := mountPlan(strings.NewReader(nested), []Device{{0, 21}}); err != nil || len(plan[0].Children) != 1 {
		t.Fatalf("child mount not preserved: %v %v", plan, err)
	}
}

func TestPinnedRootRejectsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	if err := os.Symlink("/etc", filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Open(root, unix.O_PATH|unix.O_DIRECTORY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if opened, err := openRootPath(fd, "/escape/passwd"); err == nil {
		unix.Close(opened)
		t.Fatal("followed symlink")
	}
}

type recoveryFS struct{ value string }

func (f recoveryFS) Root() (fs.Node, error) { return recoveryDir{f.value}, nil }

type recoveryDir struct{ value string }

func (d recoveryDir) Attr(_ context.Context, a *fuse.Attr) error {
	a.Mode = os.ModeDir | 0755
	return nil
}
func (d recoveryDir) Lookup(_ context.Context, name string) (fs.Node, error) {
	if name == "masked" {
		return recoveryDir{d.value + "/masked"}, nil
	}
	if name != "value" {
		return nil, syscall.ENOENT
	}
	return recoveryFile{value: d.value, File: &sysfuse.File{}}, nil
}

type recoveryFile struct {
	value string
	*sysfuse.File
}

func (f recoveryFile) Open(context.Context, *fuse.OpenRequest, *fuse.OpenResponse) (fs.Handle, error) {
	return f, nil
}

func (f recoveryFile) Attr(_ context.Context, a *fuse.Attr) error {
	a.Mode = 0444
	a.Size = uint64(len(f.value))
	return nil
}
func (f recoveryFile) ReadAll(context.Context) ([]byte, error) { return []byte(f.value), nil }

// The real FUSE mounts exist only in this test's dedicated child mount namespace.
func TestMountRecoveryPrivileged(t *testing.T) {
	if os.Getenv("SYSBOX_RECOVERY_TEST_CHILD") == "" {
		if os.Getenv("SYSBOX_RECOVERY_PRIVILEGED") != "1" {
			t.Skip("set SYSBOX_RECOVERY_PRIVILEGED=1 for isolated namespace FUSE test")
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestMountRecoveryPrivileged$", "-test.v", "-test.timeout=15s")
		cmd.Env = append(os.Environ(), "SYSBOX_RECOVERY_TEST_CHILD=1", "SYSBOX_RECOVERY_TEST_DIR="+t.TempDir())
		cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: unix.CLONE_NEWNS}
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("namespace test: %v\n%s", err, output)
		} else {
			t.Log(string(output))
		}
		return
	}
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		t.Fatal(err)
	}
	dir := os.Getenv("SYSBOX_RECOVERY_TEST_DIR")
	oldPath, secondOldPath, newPath := filepath.Join(dir, "old"), filepath.Join(dir, "second-old"), filepath.Join(dir, "new", "container")
	for _, path := range []string{oldPath, secondOldPath, newPath} {
		if err := os.MkdirAll(path, 0755); err != nil {
			t.Fatal(err)
		}
	}
	control := filepath.Join(dir, "fusectl")
	if err := os.Mkdir(control, 0700); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mount("fusectl", control, "fusectl", 0, ""); err != nil {
		t.Fatal(err)
	}
	mountFS := func(path, value string) *fuse.Conn {
		conn, err := fuse.Mount(path, fuse.FSName("sysruncfs"))
		if err != nil {
			t.Fatal(err)
		}
		go func() { _ = fs.Serve(conn, recoveryFS{value}) }()
		var st unix.Stat_t
		if err := unix.Stat(path, &st); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = os.WriteFile(filepath.Join(control, fmt.Sprint(unix.Minor(st.Dev)), "abort"), []byte("1"), 0200)
			_ = conn.Close()
		})
		return conn
	}
	old := mountFS(oldPath, "old")
	secondOld := mountFS(secondOldPath, "second-old")
	mountFS(newPath, "new")
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mount(filepath.Join(oldPath, "value"), target, "", unix.MS_BIND, ""); err != nil {
		t.Fatal(err)
	}
	oldTargetFD, err := unix.Open(target, unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	oldTargetID, err := mountID(oldTargetFD)
	unix.Close(oldTargetFD)
	if err != nil {
		t.Fatal(err)
	}
	secondTarget := filepath.Join(dir, "second-target")
	if err := os.WriteFile(secondTarget, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mount(filepath.Join(secondOldPath, "value"), secondTarget, "", unix.MS_BIND, ""); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mount("", target, "", unix.MS_BIND|unix.MS_REMOUNT|unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, ""); err != nil {
		t.Fatal(err)
	}
	// The target's own shared flag does not propagate an overmount; its parent
	// is private in this isolated namespace.
	if err := unix.Mount("", target, "", unix.MS_SHARED, ""); err != nil {
		t.Fatal(err)
	}
	tree := filepath.Join(dir, "tree")
	if err := os.Mkdir(tree, 0700); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mount(oldPath, tree, "", unix.MS_BIND, ""); err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(tree, "masked")
	if err := unix.Mount("tmpfs", child, "tmpfs", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, "size=4096"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(child, "retained"), []byte("private-child"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mount("", child, "", unix.MS_REMOUNT|unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, ""); err != nil {
		t.Fatal(err)
	}
	var stat unix.Stat_t
	if err := unix.Stat(target, &stat); err != nil {
		t.Fatal(err)
	}
	allowed := []Device{{uint32(unix.Major(stat.Dev)), uint32(unix.Minor(stat.Dev))}}
	if err := unix.Stat(secondTarget, &stat); err != nil {
		t.Fatal(err)
	}
	allowed = append(allowed, Device{uint32(unix.Major(stat.Dev)), uint32(unix.Minor(stat.Dev))})
	if allowed[0] == allowed[1] {
		t.Fatal("independent FUSE mounts share a device")
	}
	oldFD, err := unix.Open(target, unix.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	secondOldFD, err := unix.Open(secondTarget, unix.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	// systemd-resolved watches /proc/sys/kernel/hostname for errors. A
	// disconnected FUSE file must not keep that epoll watch ready forever.
	epfd, err := unix.EpollCreate1(unix.EPOLL_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(epfd)
	if err := unix.EpollCtl(epfd, unix.EPOLL_CTL_ADD, oldFD, &unix.EpollEvent{Events: unix.EPOLLERR | unix.EPOLLHUP, Fd: int32(oldFD)}); err != nil {
		t.Fatal(err)
	}
	pollEvents := make([]unix.EpollEvent, 1)
	if n, err := unix.EpollWait(epfd, pollEvents, 0); err != nil || n != 0 {
		t.Fatalf("healthy FUSE file reported error readiness: count=%d err=%v events=%v", n, err, pollEvents)
	}
	events, err := NewEvents([]uint32{allowed[0].Major<<20 | allowed[0].Minor, allowed[1].Major<<20 | allowed[1].Minor})
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	faults := make(chan Fault, 16)
	go func() {
		for {
			fault, err := events.Read()
			if err != nil {
				return
			}
			faults <- fault
		}
	}()
	// Abort only this test's FUSE connection; the private fusectl mount avoids
	// changing the host mount table and wakes bazil's blocked device reader.
	if err := os.WriteFile(filepath.Join(control, fmt.Sprint(allowed[0].Minor), "abort"), []byte("1"), 0200); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(control, fmt.Sprint(allowed[1].Minor), "abort"), []byte("1"), 0200); err != nil {
		t.Fatal(err)
	}
	old.Close()
	secondOld.Close()
	if n, err := unix.EpollWait(epfd, pollEvents, 0); err != nil || n != 0 {
		t.Fatalf("disconnected FUSE file reported error readiness: count=%d err=%v events=%v", n, err, pollEvents)
	}
	defer unix.Close(oldFD)
	defer unix.Close(secondOldFD)
	var ns unix.Stat_t
	if err := unix.Stat("/proc/self/ns/mnt", &ns); err != nil {
		t.Fatal(err)
	}
	checkFault := func(device Device) {
		t.Helper()
		select {
		case fault := <-faults:
			if fault.Device != device.Major<<20|device.Minor || fault.Namespace != ns.Ino {
				t.Fatalf("incorrect fault identity: %+v", fault)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no eBPF event for disconnected FUSE open")
		}
	}
	burst := func(path string) {
		start := make(chan struct{})
		var readers sync.WaitGroup
		for i := 0; i < 64; i++ {
			readers.Add(1)
			go func() {
				defer readers.Done()
				<-start
				if _, err := os.ReadFile(path); err == nil {
					t.Error("disconnected mount unexpectedly readable during concurrent faults")
				}
			}()
		}
		close(start)
		readers.Wait()
	}
	if _, err := os.ReadFile(target); err == nil {
		t.Fatal("disconnected mount unexpectedly readable", target)
	}
	checkFault(allowed[0])
	// A fresh cooldown key must also suppress a simultaneous first fault burst.
	burst(secondTarget)
	checkFault(allowed[1])
	burst(target)
	select {
	case fault := <-faults:
		t.Fatalf("cooldown did not suppress %+v", fault)
	case <-time.After(100 * time.Millisecond):
	}
	time.Sleep(time.Second)
	_, _ = os.ReadFile(target)
	checkFault(allowed[0])
	burst(secondTarget)
	checkFault(allowed[1])
	select {
	case fault := <-faults:
		t.Fatalf("expired cooldown emitted duplicates: %+v", fault)
	case <-time.After(100 * time.Millisecond):
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resultPath := filepath.Join(dir, "repair-result")
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMountRecoveryForeignNamespace$", "-test.timeout=10s")
	cmd.Env = append(os.Environ(), "SYSBOX_RECOVERY_FOREIGN_PID="+strconv.Itoa(os.Getpid()), "SYSBOX_RECOVERY_FOREIGN_DEVICES="+fmt.Sprintf("%d,%d", allowed[0].Minor, allowed[1].Minor), "SYSBOX_RECOVERY_FOREIGN_BASE="+filepath.Join(dir, "new"), "SYSBOX_RECOVERY_FOREIGN_RESULT="+resultPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: unix.CLONE_NEWNS}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("foreign namespace repair: %v: %s", err, output)
	}
	result, err := os.ReadFile(resultPath)
	if err != nil {
		t.Fatal(err)
	}
	var completed []string
	err = json.Unmarshal(result, &completed)
	if err != nil {
		t.Fatal(err)
	}
	foundChild := false
	for _, path := range completed {
		if path == child {
			foundChild = true
		}
	}
	if !foundChild {
		t.Fatal("preserved child missing from mount-policy refresh paths")
	}
	if !slices.Contains(completed, target) || !slices.Contains(completed, secondTarget) {
		t.Fatalf("batch repair missed a target: %v", completed)
	}
	retained, err := os.ReadFile(filepath.Join(child, "retained"))
	if err != nil || string(retained) != "private-child" {
		t.Fatalf("lost masked child: %q %v", retained, err)
	}
	var childFlags unix.Statfs_t
	if err := unix.Statfs(child, &childFlags); err != nil || childFlags.Flags&unix.ST_RDONLY == 0 {
		t.Fatalf("child attributes lost: %v %v", childFlags, err)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "new" {
		t.Fatalf("recovered open: %q %v", data, err)
	}
	if data, err := os.ReadFile(secondTarget); err != nil || string(data) != "new" {
		t.Fatalf("second recovered open: %q %v", data, err)
	}
	mountsAfter, err := mountinfo.GetMounts(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, mount := range mountsAfter {
		if mount.ID == oldTargetID {
			t.Fatalf("covered old mount %d remains after recovery", oldTargetID)
		}
	}
	if _, err := unix.Read(oldFD, make([]byte, 16)); err == nil {
		t.Fatal("old descriptor unexpectedly repaired")
	}
	if _, err := unix.Read(secondOldFD, make([]byte, 16)); err == nil {
		t.Fatal("second old descriptor unexpectedly repaired")
	}
	var flags unix.Statfs_t
	if err := unix.Statfs(target, &flags); err != nil {
		t.Fatal(err)
	}
	expected := int64(unix.ST_RDONLY | unix.ST_NOSUID | unix.ST_NODEV | unix.ST_NOEXEC)
	if flags.Flags&expected != expected {
		t.Fatalf("lost mount attributes: %x", flags.Flags)
	}
	if paths, err := RepairMounts(ctx, os.Getpid(), filepath.Join(dir, "new"), "container", allowed); err != nil || len(paths) != 0 {
		t.Fatalf("retry not idempotent: paths=%v err=%v", paths, err)
	}
	// A silent disconnection has no read/open fault to drive the BPF path.
	// The fallback must still be able to replace it and leave later scans idle.
	silentPath := filepath.Join(dir, "silent")
	if err := os.Mkdir(silentPath, 0755); err != nil {
		t.Fatal(err)
	}
	silent := mountFS(silentPath, "silent")
	silentTarget := filepath.Join(dir, "silent-target")
	if err := os.WriteFile(silentTarget, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mount(filepath.Join(silentPath, "value"), silentTarget, "", unix.MS_BIND, ""); err != nil {
		t.Fatal(err)
	}
	if err := unix.Stat(silentTarget, &stat); err != nil {
		t.Fatal(err)
	}
	silentDevice := Device{uint32(unix.Major(stat.Dev)), uint32(unix.Minor(stat.Dev))}
	if err := os.WriteFile(filepath.Join(control, fmt.Sprint(silentDevice.Minor), "abort"), []byte("1"), 0200); err != nil {
		t.Fatal(err)
	}
	silent.Close()
	paths, err := RepairMounts(ctx, os.Getpid(), filepath.Join(dir, "new"), "container", []Device{silentDevice})
	if err != nil || !slices.Contains(paths, silentTarget) {
		t.Fatalf("silent recovery paths=%v err=%v", paths, err)
	}
	if data, err := os.ReadFile(silentTarget); err != nil || string(data) != "new" {
		t.Fatalf("silent recovery read=%q err=%v", data, err)
	}
	paths, err = RepairMounts(ctx, os.Getpid(), filepath.Join(dir, "new"), "container", []Device{silentDevice})
	if err != nil || len(paths) != 0 {
		t.Fatalf("silent recovery repeated paths=%v err=%v", paths, err)
	}
	// The OCI setup bind-mounts individual FUSE files over procfs files.
	// Exercise that exact mount shape as well as the temporary file targets.
	procOldPath := filepath.Join(dir, "proc-old")
	if err := os.Mkdir(procOldPath, 0755); err != nil {
		t.Fatal(err)
	}
	procOld := mountFS(procOldPath, "proc-old")
	procTarget := "/proc/meminfo"
	if err := unix.Mount(filepath.Join(procOldPath, "value"), procTarget, "", unix.MS_BIND, ""); err != nil {
		t.Fatal(err)
	}
	if err := unix.Stat(procTarget, &stat); err != nil {
		t.Fatal(err)
	}
	procDevice := Device{uint32(unix.Major(stat.Dev)), uint32(unix.Minor(stat.Dev))}
	if err := os.WriteFile(filepath.Join(control, fmt.Sprint(procDevice.Minor), "abort"), []byte("1"), 0200); err != nil {
		t.Fatal(err)
	}
	procOld.Close()
	paths, err = RepairMounts(ctx, os.Getpid(), filepath.Join(dir, "new"), "container", []Device{procDevice})
	if err != nil || !slices.Contains(paths, procTarget) {
		t.Fatalf("proc file recovery paths=%v err=%v", paths, err)
	}
	if data, err := os.ReadFile(procTarget); err != nil || string(data) != "new" {
		t.Fatalf("proc file recovery read=%q err=%v", data, err)
	}
	// systemd services can have their own mount namespace with a shared /proc.
	// The helper must first make that parent a slave so the replacement stays
	// inside the service namespace.
	if err := unix.Mount("", "/proc", "", unix.MS_SHARED, ""); err != nil {
		t.Fatal(err)
	}
	sharedOldPath := filepath.Join(dir, "shared-proc-old")
	if err := os.Mkdir(sharedOldPath, 0755); err != nil {
		t.Fatal(err)
	}
	sharedOld := mountFS(sharedOldPath, "shared-proc-old")
	sharedTarget := "/proc/cpuinfo"
	if err := unix.Mount(filepath.Join(sharedOldPath, "value"), sharedTarget, "", unix.MS_BIND, ""); err != nil {
		t.Fatal(err)
	}
	if err := unix.Stat(sharedTarget, &stat); err != nil {
		t.Fatal(err)
	}
	sharedDevice := Device{uint32(unix.Major(stat.Dev)), uint32(unix.Minor(stat.Dev))}
	if err := os.WriteFile(filepath.Join(control, fmt.Sprint(sharedDevice.Minor), "abort"), []byte("1"), 0200); err != nil {
		t.Fatal(err)
	}
	sharedOld.Close()
	paths, err = RepairMounts(ctx, os.Getpid(), filepath.Join(dir, "new"), "container", []Device{sharedDevice})
	if err != nil || !slices.Contains(paths, sharedTarget) {
		t.Fatalf("shared proc recovery paths=%v err=%v", paths, err)
	}
	if data, err := os.ReadFile(sharedTarget); err != nil || string(data) != "new" {
		t.Fatalf("shared proc recovery read=%q err=%v", data, err)
	}
	// A nested FUSE mount must be repaired before its disconnected parent.
	// The first pass leaves the parent untouched; the second preserves the
	// already repaired child while replacing that parent.
	nestedParentPath, nestedChildPath, nestedTarget := filepath.Join(dir, "nested-parent"), filepath.Join(dir, "nested-child"), filepath.Join(dir, "nested-target")
	for _, path := range []string{nestedParentPath, nestedChildPath, nestedTarget} {
		if err := os.Mkdir(path, 0755); err != nil {
			t.Fatal(err)
		}
	}
	nestedParent := mountFS(nestedParentPath, "parent-old")
	nestedChild := mountFS(nestedChildPath, "child-old")
	if err := unix.Mount(nestedParentPath, nestedTarget, "", unix.MS_BIND, ""); err != nil {
		t.Fatal(err)
	}
	nestedChildTarget := filepath.Join(nestedTarget, "masked", "value")
	if err := unix.Mount(filepath.Join(nestedChildPath, "value"), nestedChildTarget, "", unix.MS_BIND, ""); err != nil {
		t.Fatal(err)
	}
	if err := unix.Stat(nestedTarget, &stat); err != nil {
		t.Fatal(err)
	}
	nestedParentDevice := Device{uint32(unix.Major(stat.Dev)), uint32(unix.Minor(stat.Dev))}
	if err := unix.Stat(nestedChildTarget, &stat); err != nil {
		t.Fatal(err)
	}
	nestedChildDevice := Device{uint32(unix.Major(stat.Dev)), uint32(unix.Minor(stat.Dev))}
	for _, dev := range []Device{nestedParentDevice, nestedChildDevice} {
		if err := os.WriteFile(filepath.Join(control, fmt.Sprint(dev.Minor), "abort"), []byte("1"), 0200); err != nil {
			t.Fatal(err)
		}
	}
	nestedParent.Close()
	nestedChild.Close()
	paths, err = RepairMounts(ctx, os.Getpid(), filepath.Join(dir, "new"), "container", []Device{nestedParentDevice, nestedChildDevice})
	if !errors.Is(err, ErrUnsupportedPropagation) || !slices.Contains(paths, nestedChildTarget) || slices.Contains(paths, nestedTarget) {
		t.Fatalf("nested first pass paths=%v err=%v", paths, err)
	}
	if data, err := os.ReadFile(nestedChildTarget); err != nil || string(data) != "new" {
		t.Fatalf("nested child recovery read=%q err=%v", data, err)
	}
	paths, err = RepairMounts(ctx, os.Getpid(), filepath.Join(dir, "new"), "container", []Device{nestedParentDevice})
	if err != nil || !slices.Contains(paths, nestedTarget) {
		t.Fatalf("nested parent recovery paths=%v err=%v", paths, err)
	}
	if data, err := os.ReadFile(filepath.Join(nestedTarget, "value")); err != nil || string(data) != "new" {
		t.Fatalf("nested parent recovery read=%q err=%v", data, err)
	}
}

func TestCoveredFileMountDetachesByPinnedFD(t *testing.T) {
	if os.Getenv("SYSRUNC_MOUNT_DETACH_CHILD") == "" {
		if os.Getenv("SYSRUNC_RECOVERY_PRIVILEGED") != "1" {
			t.Skip("requires isolated mount namespace")
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestCoveredFileMountDetachesByPinnedFD$", "-test.v")
		cmd.Env = append(os.Environ(), "SYSRUNC_MOUNT_DETACH_CHILD=1", "SYSRUNC_MOUNT_DETACH_DIR="+t.TempDir())
		cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: unix.CLONE_NEWNS}
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("isolated mount test: %v: %s", err, output)
		}
		return
	}
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		t.Fatal(err)
	}
	dir := os.Getenv("SYSRUNC_MOUNT_DETACH_DIR")
	old, replacement, target := filepath.Join(dir, "old"), filepath.Join(dir, "replacement"), filepath.Join(dir, "target")
	for _, path := range []string{old, replacement, target} {
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := unix.Mount(old, target, "", unix.MS_BIND, ""); err != nil {
		t.Fatal(err)
	}
	oldFD, err := unix.Open(target, unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(oldFD)
	oldID, err := mountID(oldFD)
	if err != nil {
		t.Fatal(err)
	}
	newFD, err := unix.OpenTree(unix.AT_FDCWD, replacement, unix.OPEN_TREE_CLONE|unix.OPEN_TREE_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(newFD)
	if err := unix.Unmount(fmt.Sprintf("/proc/self/fd/%d", oldFD), unix.MNT_DETACH); err != nil {
		t.Fatal(err)
	}
	if err := unix.MoveMount(newFD, "", unix.AT_FDCWD, target, unix.MOVE_MOUNT_F_EMPTY_PATH); err != nil {
		t.Fatal(err)
	}
	mounts, err := mountinfo.GetMounts(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, mount := range mounts {
		if mount.ID == oldID {
			t.Fatalf("old mount %d remains", oldID)
		}
	}
}

func TestReusedDeviceBelongingToLiveHostSession(t *testing.T) {
	mounts, err := mountinfo.GetMountsFromReader(strings.NewReader("11 1 0:22 / /var/lib/sysruncfs/other rw - fuse sysruncfs rw\n12 1 0:23 / /outside rw - fuse sysruncfs rw\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !deviceInHostTree(mounts, "/var/lib/sysruncfs", Device{0, 22}) {
		t.Fatal("live reused device accepted")
	}
	if deviceInHostTree(mounts, "/var/lib/sysruncfs", Device{0, 23}) {
		t.Fatal("unrelated tree rejected")
	}
	if deviceInHostTree(mounts, "/var/lib/sysbox", Device{0, 22}) {
		t.Fatal("path prefix boundary ignored")
	}
}

func TestMountRecoveryForeignNamespace(t *testing.T) {
	pid, err := strconv.Atoi(os.Getenv("SYSBOX_RECOVERY_FOREIGN_PID"))
	if err != nil {
		t.Skip("invoked only by privileged recovery test")
	}
	var allowed []Device
	for _, value := range strings.Split(os.Getenv("SYSBOX_RECOVERY_FOREIGN_DEVICES"), ",") {
		minor, err := strconv.Atoi(value)
		if err != nil {
			t.Fatal(err)
		}
		allowed = append(allowed, Device{0, uint32(minor)})
	}
	paths, err := RepairMounts(context.Background(), pid, os.Getenv("SYSBOX_RECOVERY_FOREIGN_BASE"), "container", allowed)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(paths)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(os.Getenv("SYSBOX_RECOVERY_FOREIGN_RESULT"), data, 0600); err != nil {
		t.Fatal(err)
	}
}

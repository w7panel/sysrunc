package seccomp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	specs "github.com/opencontainers/runtime-spec/specs-go"
	"github.com/w7panel/sysrunc/fs/internal/oci"
	pb "github.com/w7panel/sysrunc/pkg/ipc/api/fs/v1"
	grpc "github.com/w7panel/sysrunc/pkg/ipc/sysruncFsGrpc"
	"golang.org/x/sys/unix"
)

// The opt-in test must be run as root in an isolated mount namespace with a
// working /dev/fuse. It exercises the full daemon, not an RPC stand-in.
const ociFuseProbe = `#define _GNU_SOURCE
#include <stdio.h>
#include <string.h>
#include <signal.h>
#include <fcntl.h>
#include <sys/epoll.h>
#include <sys/prctl.h>
#include <sys/statfs.h>
#include <sys/ioctl.h>
#include <sys/mount.h>
#include <sys/stat.h>
#include <sys/wait.h>
#include <errno.h>
#include <sched.h>
#include <sys/socket.h>
#include <net/if.h>
#include <unistd.h>
#define FUSE_MAGIC 0x65735546
static void on_term(int signal_number) { _exit(128 + signal_number); }
static int check(const char *path) {
    struct statfs st;
    if (statfs(path, &st) || st.f_type != FUSE_MAGIC) return 1;
    FILE *f = fopen(path, "r");
    if (!f) return 2;
    char data[128];
    size_t n = fread(data, 1, sizeof(data), f);
    fclose(f);
    return n == 0;
}
int main(int argc, char **argv) {
    if (check("/proc/cpuinfo") || check("/proc/meminfo") ||
        check("/proc/sys/kernel/threads-max") ||
        check("/sys/devices/system/cpu/online") ||
        check("/proc/uptime")) return 10;
    if (argc > 1 && (strcmp(argv[1], "foreground-sysfs") == 0 || strcmp(argv[1], "foreground-sysfs-passthrough") == 0)) {
        if (unshare(CLONE_NEWNET)) { perror("nested network namespace"); return 39; }
        int network = socket(AF_INET, SOCK_DGRAM, 0);
        struct ifreq interface = {0};
        strcpy(interface.ifr_name, "lo");
        interface.ifr_mtu = 12345;
        if (network < 0 || ioctl(network, SIOCSIFMTU, &interface)) { perror("set isolated MTU"); return 40; }
        strcpy(interface.ifr_newname, "nested-lo");
        if (ioctl(network, SIOCSIFNAME, &interface)) { perror("rename isolated interface"); return 41; }
        close(network);
        int failures = 0;
        for (int i=0; i<10; i++) {
            int fd = open("/sys/devices/virtual/net/nested-lo/mtu", O_RDONLY);
            if (fd < 0) {
                failures++; continue;
            }
            char mtu[32] = {0};
            if (read(fd, mtu, sizeof(mtu)-1) <= 0 || strcmp(mtu, "12345\n")) { close(fd); return 38; }
            close(fd);
        }
        if (failures) { fprintf(stderr, "sysfs passthrough failed: %d/10\n", failures); return 37; }
    }
    if (argc > 1 && strcmp(argv[1], "foreground-sysfs") == 0) {
        // mount/umount2 走原生内核；新挂载不会自动复制已有 FUSE 子挂载。
        pid_t child = fork();
        if (child < 0) return 36;
        if (child == 0) {
            if (unshare(CLONE_NEWNS) || mount(NULL, "/", NULL, MS_REC|MS_PRIVATE, NULL) ||
                umount2("/sys", MNT_DETACH)) _exit(36);
            _exit(0);
        }
        int status = 0;
        if (waitpid(child, &status, 0) != child || !WIFEXITED(status) || WEXITSTATUS(status)) return 36;
        struct statfs before, after, clone;
        if (statfs("/sys/fs/cgroup", &before)) return 30;
        const char *target = "/dev/sysrunc-readonly-sysfs";
        if (mkdir(target, 0755) || mount("sysfs", target, "sysfs", MS_RDONLY|MS_NOSUID|MS_NODEV|MS_NOEXEC, "")) {
            perror("readonly sysfs mount"); return 31;
        }
        const char *paths[] = {"/dev/sysrunc-readonly-sysfs", "/dev/sysrunc-readonly-sysfs/fs/cgroup",
            "/dev/sysrunc-readonly-sysfs/devices/virtual", "/dev/sysrunc-readonly-sysfs/devices/system/cpu/online"};
        unsigned long flags = MS_RDONLY|MS_NOSUID|MS_NODEV|MS_NOEXEC;
        for (int i=0; i<4; i++) {
            if (statfs(paths[i], &clone) || (clone.f_flags & flags) != flags) {
                fprintf(stderr, "incomplete readonly subtree: %s\n", paths[i]); return 32;
            }
        }
        if (statfs("/sys/fs/cgroup", &after) || before.f_flags != after.f_flags) return 33;
        if (access("/dev/sysrunc-readonly-sysfs/class/net/nested-lo", F_OK) ||
            access("/dev/sysrunc-readonly-sysfs/class/net/lo", F_OK) == 0) return 42;
        if (statfs(target, &clone) || clone.f_type != 0x62656572) return 34;
        FILE *online = fopen("/dev/sysrunc-readonly-sysfs/devices/system/cpu/online", "r");
        if (!online || fgetc(online) == EOF) return 34;
        fclose(online);
        if (umount2(target, MNT_DETACH) || rmdir(target)) {
            perror("remove readonly sysfs mount"); return 35;
        }
    }
    FILE *uptime = fopen("/proc/uptime", "r");
    if (!uptime) return 14;
    double seconds = -1;
    int scanned = fscanf(uptime, "%lf", &seconds);
    fclose(uptime);
    if (scanned != 1 || seconds < 0 || seconds > 60) return 15;
    FILE *f = fopen("/proc/self/mountinfo", "r");
    if (!f) return 11;
    char *line = NULL; size_t cap = 0; int mounts = 0, cpu = 0;
    while (getline(&line, &cap, f) > 0) {
        if (!strstr(line, " - fuse sysruncfs ")) continue;
        mounts++;
        if (strstr(line, " /proc/cpuinfo ") && strstr(line, " ro,")) cpu = 1;
    }
    fclose(f);
    if (mounts != 14 || !cpu) return 12;
    if (argc > 1 && strcmp(argv[1], "exec") == 0) {
        puts("real-fuse-exec-ok");
        return 0;
    }
    if (argc > 1 && strcmp(argv[1], "foreground-fd") == 0) {
        char marker[16] = {0};
        if (read(3, marker, sizeof(marker)) != 15 || strcmp(marker, "inherited-fd-ok")) return 16;
    }
    if (argc > 1 && strcmp(argv[1], "foreground-offset") == 0) {
        int fd = open("/proc/sys/kernel/hostname", O_RDONLY | O_CLOEXEC);
        if (fd < 0) return 26;
        char full[128] = {0};
        ssize_t count = pread(fd, full, sizeof(full), 0);
        char partial[1] = {0};
        ssize_t got = pread(fd, partial, sizeof(partial), 1);
        close(fd);
        if (count < 2 || got != 1 || partial[0] != full[1]) return 27;
    }
    if (argc > 1 && strcmp(argv[1], "foreground-sysctl") == 0) {
        FILE *sysctl = fopen("/proc/sys/net/core/somaxconn", "r");
        int value = 0;
        if (!sysctl || fscanf(sysctl, "%d", &value) != 1 || value != 2048) {
            fprintf(stderr, "somaxconn read failed or disagreed: value=%d\n", value);
            return 18;
        }
        fclose(sysctl);
    }
    if (argc > 1 && (strcmp(argv[1], "foreground-nonblock") == 0 ||
                     strcmp(argv[1], "foreground-journald") == 0)) {
        int journald = strcmp(argv[1], "foreground-journald") == 0;
        if (prctl(PR_SET_NAME, journald ? "systemd-journal" : "systemd-resolve") != 0) return 20;
        int fd = open("/proc/sys/kernel/hostname", O_RDONLY | O_NONBLOCK | O_NOCTTY | O_CLOEXEC);
        if (fd < 0 || !(fcntl(fd, F_GETFL) & O_NONBLOCK)) return 21;
        char link[128];
        char path[64];
        snprintf(path, sizeof(path), "/proc/self/fd/%d", fd);
        ssize_t size = readlink(path, link, sizeof(link) - 1);
        if (size < 0 || size >= (ssize_t)sizeof(link) - 1) return 22;
        link[size] = 0;
        if (strcmp(link, "/proc/sys/kernel/hostname") != 0) {
            fprintf(stderr, "unexpected hostname FD for %s: %s\n", argv[1], link);
            return 23;
        }
        if (journald) {
            int pollfd = epoll_create1(EPOLL_CLOEXEC);
            struct epoll_event event = { .events = EPOLLIN };
            if (pollfd < 0 || epoll_ctl(pollfd, EPOLL_CTL_ADD, fd, &event) != 0) return 25;
            close(pollfd);
        }
        char hostname[128];
        if (read(fd, hostname, sizeof(hostname)) <= 0) return 24;
        close(fd);
    }
    if (argc > 1 && strcmp(argv[1], "foreground-tty") == 0) {
        if (!isatty(0) || !isatty(1) || !isatty(2)) return 17;
        puts("real-fuse-tty-ok");
        fflush(stdout);
        char input[32];
        if (!fgets(input, sizeof(input), stdin) || strcmp(input, "tty-input-ok\n")) return 19;
        struct winsize size;
        if (ioctl(0, TIOCGWINSZ, &size) || size.ws_row != 40 || size.ws_col != 100) return 20;
        puts("real-fuse-tty-io-ok");
        fflush(stdout);
    }
    if (argc > 1 && strcmp(argv[1], "foreground-signal") == 0) signal(SIGTERM, on_term);
    f = fopen("/proof-output/result", "w");
    if (!f) return 13;
    fputs("real-fuse-start-ok\n", f);
    fclose(f);
    if (argc > 1 && (strcmp(argv[1], "foreground") == 0 ||
                     strcmp(argv[1], "foreground-fd") == 0 ||
                     strcmp(argv[1], "foreground-tty") == 0 ||
                     strcmp(argv[1], "foreground-nonblock") == 0 ||
                     strcmp(argv[1], "foreground-journald") == 0 ||
                     strcmp(argv[1], "foreground-sysfs") == 0 ||
                     strcmp(argv[1], "foreground-sysfs-passthrough") == 0 ||
                     strcmp(argv[1], "foreground-sysctl") == 0 ||
                     strcmp(argv[1], "foreground-offset") == 0)) return 0;
    if (argc > 1 && strcmp(argv[1], "foreground-exit") == 0) return 42;
    if (argc > 1 && strcmp(argv[1], "foreground-signal") == 0) {
        for (;;) pause();
    }
    sleep(argc > 1 && strcmp(argv[1], "hold") == 0 ? 180 : 60);
    return 0;
}
`

const ociSpecialProbe = `#include <stdio.h>
#include <string.h>
#include <sys/statfs.h>
#include <unistd.h>
int main(int argc, char **argv) {
    int verify = 0, fs = 0;
    for (int i = 1; i < argc; i++) {
        if (strcmp(argv[i], "verify") == 0) verify = 1;
        if (strcmp(argv[i], "fs") == 0) fs = 1;
    }
    if (verify) {
        FILE *old = fopen("/var/lib/docker/created.txt", "r");
        if (!old) return 15;
        char prior[32] = {0};
        size_t got = fread(prior, 1, sizeof(prior) - 1, old);
        fclose(old);
        if (got == 0 || strcmp(prior, "persistent-data\n")) return 16;
    }
    FILE *f = fopen("/var/lib/docker/seed.txt", "r");
    if (!f) return 10;
    char data[32] = {0};
    size_t n = fread(data, 1, sizeof(data) - 1, f);
    fclose(f);
    if (n == 0 || strcmp(data, "image-data\n")) return 11;
    f = fopen("/var/lib/docker/created.txt", "w");
    if (!f) return 12;
    fputs("persistent-data\n", f);
    fclose(f);
    if (fs) {
        struct statfs st;
        if (statfs("/proc/cpuinfo", &st) || st.f_type != 0x65735546) return 13;
    }
    f = fopen("/proof-output/result", "w");
    if (!f) return 14;
    fputs("real-special-start-ok\n", f);
    fclose(f);
    sleep(60);
    return 0;
}
`

const ociContainerdProbe = `#include <stdio.h>
#include <sys/statfs.h>
int main(void) {
    struct statfs st;
    if (statfs("/proc/cpuinfo", &st) || st.f_type != 0x65735546) return 10;
    FILE *f = fopen("/proc/cpuinfo", "r");
    if (!f) return 11;
    char data[64];
    size_t n = fread(data, 1, sizeof(data), f);
    fclose(f);
    if (!n) return 12;
    f = fopen("/proof-output/result", "w");
    if (!f) return 13;
    fputs("containerd-real-fuse-ok\n", f);
    fclose(f);
    return 0;
}
`

func TestOCIRealFuseIntegration(t *testing.T) {
	if os.Getenv("SYSRUNC_OCI_FUSE_INTEGRATION") != "1" {
		t.Skip("set SYSRUNC_OCI_FUSE_INTEGRATION=1 in a private mount namespace")
	}
	if namespace, err := os.Readlink("/proc/self/ns/pid"); err == nil {
		t.Logf("integration PID namespace: %s", namespace)
	}
	if len(strings.Fields(os.Getenv("SYSRUNC_OCI_RUNTIMES"))) < 2 {
		t.Fatal("set SYSRUNC_OCI_RUNTIMES to at least two unmodified OCI runtime paths")
	}
	selfNS, err := os.Readlink("/proc/self/ns/mnt")
	if err != nil {
		t.Fatal(err)
	}
	initNS, err := os.Readlink("/proc/1/ns/mnt")
	if err != nil {
		t.Fatal(err)
	}
	// With --mount-proc in a private PID namespace, /proc/1 is the test
	// namespace's init and has the same mount namespace as this process.
	// Require an explicit marker for that invocation; otherwise compare with
	// the host init as before.
	if selfNS == initNS && os.Getenv("SYSRUNC_OCI_PRIVATE_MOUNT_NS") != "1" {
		t.Fatal("run this test under unshare -m --propagation private; set SYSRUNC_OCI_PRIVATE_MOUNT_NS=1 with unshare -m -p -f --mount-proc")
	}
	if f, err := os.OpenFile("/dev/fuse", os.O_RDWR, 0); err != nil {
		t.Fatalf("real /dev/fuse required: %v", err)
	} else {
		f.Close()
	}
	if err := os.MkdirAll("/run/sysrunc", 0700); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mount("tmpfs", "/run/sysrunc", "tmpfs", 0, "mode=0700"); err != nil {
		t.Fatalf("isolate FS sockets: %v", err)
	}
	t.Cleanup(func() { _ = unix.Unmount("/run/sysrunc", 0) })

	prebuiltDir := os.Getenv("SYSRUNC_OCI_TEST_BIN_DIR")
	binDir := prebuiltDir
	if prebuiltDir == "" {
		binDir = t.TempDir()
	} else if !filepath.IsAbs(prebuiltDir) {
		t.Fatal("SYSRUNC_OCI_TEST_BIN_DIR must be an absolute path")
	}
	for _, name := range []string{"sysrunc-fs", "sysrunc-oci-runtime", "sysrunc-oci-prep", "sysrunc-oci-hook", "sysrunc-runtime-config"} {
		path := filepath.Join(binDir, name)
		if prebuiltDir != "" {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatalf("inspect prebuilt %s: %v", path, err)
			}
			if !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
				t.Fatalf("prebuilt %s must be an executable file", path)
			}
			continue
		}
		cmd := exec.Command("go", "build", "-o", path, "../cmd/"+name)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v: %s", name, err, out)
		}
	}
	probe := filepath.Join(binDir, "probe")
	compile := exec.Command("cc", "-static", "-O2", "-x", "c", "-o", probe, "-")
	compile.Stdin = strings.NewReader(ociFuseProbe)
	if out, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("compile real FUSE probe: %v: %s", err, out)
	}
	specialProbe := filepath.Join(binDir, "special-probe")
	compile = exec.Command("cc", "-static", "-O2", "-x", "c", "-o", specialProbe, "-")
	compile.Stdin = strings.NewReader(ociSpecialProbe)
	if out, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("compile real special mount probe: %v: %s", err, out)
	}
	fuseMount := filepath.Join(t.TempDir(), "fuse")
	if err := os.Mkdir(fuseMount, 0700); err != nil {
		t.Fatal(err)
	}
	fsLogPath := filepath.Join(t.TempDir(), "sysrunc-fs.log")
	fsLog, err := os.Create(fsLogPath)
	if err != nil {
		t.Fatal(err)
	}
	fs := exec.Command(filepath.Join(binDir, "sysrunc-fs"), "--mountpoint", fuseMount, "--log-level", "info")
	fs.Stdout, fs.Stderr = fsLog, fsLog
	if err := fs.Start(); err != nil {
		fsLog.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = fs.Process.Signal(unix.SIGTERM)
		done := make(chan struct{})
		go func() { _ = fs.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = fs.Process.Kill()
			<-done
		}
		_ = fsLog.Close()
		_ = os.Remove("/run/sysrunc/sysfs.sock")
		_ = os.Remove("/run/sysrunc/sysfs-seccomp.sock")
	})
	waitUntil(t, 20*time.Second, func() bool {
		_, err := os.Stat("/run/sysrunc/sysfs.sock")
		return err == nil
	}, func() string {
		data, _ := os.ReadFile(fsLogPath)
		return string(data)
	})

	for i, runtimePath := range strings.Fields(os.Getenv("SYSRUNC_OCI_RUNTIMES")) {
		runtimeEnv := "SYSRUNC_OCI_RUNTIME=" + runtimePath
		if i == 1 {
			if err := os.WriteFile(filepath.Join(binDir, "sysrunc-oci-runtime.runtime"), []byte(runtimePath+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			runtimeEnv = "SYSRUNC_OCI_RUNTIME="
		}
		t.Run(filepath.Base(runtimePath), func(t *testing.T) {
			if os.Getenv("SYSRUNC_OCI_IDLE_LOAD") == "1" {
				t.Run("idle-load", func(t *testing.T) {
					const windows = 3
					const interval = 10 * time.Second
					var baseline [windows]isolatedFSIdleSample
					for window := range baseline {
						baseline[window] = measureIsolatedFSIdle(t, fs.Process.Pid, interval)
					}
					testOCIRealFuseRuntimeWithIdle(t, binDir, probe, runtimeEnv, "standard", "run-detached", func(t *testing.T) {
						for window := range baseline {
							loaded := measureIsolatedFSIdle(t, fs.Process.Pid, interval)
							t.Logf("isolated FS idle: runtime=%s window=%d seconds=%d baseline_cpu_ms=%.1f loaded_cpu_ms=%.1f baseline_pss_kib=%d loaded_pss_kib=%d", runtimePath, window+1, int(interval.Seconds()), baseline[window].cpuMS, loaded.cpuMS, baseline[window].pssKiB, loaded.pssKiB)
						}
					})
				})
			}
			for _, security := range []string{"standard", "nested-system"} {
				t.Run(security, func(t *testing.T) {
					for _, mode := range []string{"create", "run-detached", "run-foreground", "run-foreground-exit", "run-foreground-cleanup", "run-foreground-signal", "run-foreground-fd", "run-foreground-tty", "run-foreground-sysctl", "run-foreground-offset", "run-foreground-nonblock", "run-foreground-journald", "run-foreground-sysfs", "run-foreground-sysfs-passthrough"} {
						if strings.HasPrefix(mode, "run-foreground-sysfs") && security != "nested-system" {
							continue
						}
						t.Run(mode, func(t *testing.T) {
							testOCIRealFuseRuntime(t, binDir, probe, runtimeEnv, security, mode)
						})
					}
				})
			}
			for _, fuseEnabled := range []bool{false, true} {
				name := "rootfs-only"
				if fuseEnabled {
					name = "fs-and-rootfs"
				}
				t.Run(name, func(t *testing.T) {
					testOCIRealSpecialRuntime(t, binDir, specialProbe, runtimeEnv, fuseEnabled, fsLogPath)
				})
			}
		})
	}
	t.Run("containerd-shim", func(t *testing.T) {
		testOCIRealFuseContainerd(t, binDir)
	})
	t.Run("containerd-CRI", func(t *testing.T) {
		crictl := os.Getenv("SYSRUNC_OCI_CRICTL")
		if crictl == "" {
			t.Skip("set SYSRUNC_OCI_CRICTL to test the real containerd CRI handler")
		}
		if _, err := os.Stat(crictl); err != nil {
			t.Fatalf("CRI client %s: %v", crictl, err)
		}
		work := t.TempDir()
		script := filepath.Join("testdata", "oci_cri_real_fuse.sh")
		cmd := exec.Command("sh", script, work, binDir, crictl)
		cmd.Env = append(os.Environ(), "SYSRUNC_OCI_RUNTIME=")
		if out, err := cmd.CombinedOutput(); err != nil {
			logs, _ := os.ReadFile(filepath.Join(work, "containerd.log"))
			t.Fatalf("real containerd CRI: %v: %s\ncontainerd log:\n%s", err, out, logs)
		} else {
			t.Logf("%s", out)
		}
	})
}

type isolatedFSIdleSample struct {
	cpuMS  float64
	pssKiB uint64
}

func measureIsolatedFSIdle(t *testing.T, pid int, duration time.Duration) isolatedFSIdleSample {
	t.Helper()
	tickOutput, err := exec.Command("getconf", "CLK_TCK").Output()
	if err != nil {
		t.Fatalf("read CLK_TCK: %v", err)
	}
	ticksPerSecond, err := strconv.ParseUint(strings.TrimSpace(string(tickOutput)), 10, 64)
	if err != nil || ticksPerSecond == 0 {
		t.Fatalf("invalid CLK_TCK %q: %v", tickOutput, err)
	}
	type processStat struct {
		cpuTicks uint64
		pssKiB   uint64
	}
	readProcess := func(processPID int) processStat {
		stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", processPID))
		if err != nil {
			t.Fatal(err)
		}
		end := bytes.LastIndexByte(stat, ')')
		if end < 0 {
			t.Fatalf("invalid FS process stat: %q", stat)
		}
		fields := strings.Fields(string(stat[end+1:]))
		if len(fields) <= 12 {
			t.Fatalf("short FS process stat: %q", stat)
		}
		user, err := strconv.ParseUint(fields[11], 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		system, err := strconv.ParseUint(fields[12], 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		rollup, err := os.ReadFile(fmt.Sprintf("/proc/%d/smaps_rollup", processPID))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(rollup), "\n") {
			if strings.HasPrefix(line, "Pss:") {
				parts := strings.Fields(line)
				value, err := strconv.ParseUint(parts[1], 10, 64)
				if err != nil {
					t.Fatal(err)
				}
				return processStat{cpuTicks: user + system, pssKiB: value}
			}
		}
		t.Fatalf("FS process %d smaps_rollup has no Pss", processPID)
		return processStat{}
	}
	readGroup := func() (map[int]processStat, uint64, uint64) {
		processes := map[int]processStat{pid: readProcess(pid)}
		tasks, err := os.ReadDir(fmt.Sprintf("/proc/%d/task", pid))
		if err != nil {
			t.Fatal(err)
		}
		roles := make(map[string]bool)
		for _, task := range tasks {
			children, err := os.ReadFile(fmt.Sprintf("/proc/%d/task/%s/children", pid, task.Name()))
			if os.IsNotExist(err) {
				continue // A Go thread can exit while task entries are scanned.
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, value := range strings.Fields(string(children)) {
				childPID, err := strconv.Atoi(value)
				if err != nil {
					t.Fatal(err)
				}
				if _, known := processes[childPID]; known {
					continue
				}
				cmdline, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", childPID))
				if err != nil {
					t.Fatal(err)
				}
				args := strings.Split(strings.TrimRight(string(cmdline), "\x00"), "\x00")
				if len(args) != 3 || args[1] != "--worker" || (args[2] != "proc" && args[2] != "fuse" && args[2] != "ticker") {
					t.Fatalf("unexpected FS child %d: %q", childPID, args)
				}
				if roles[args[2]] {
					t.Fatalf("duplicate FS worker role %s", args[2])
				}
				roles[args[2]] = true
				processes[childPID] = readProcess(childPID)
			}
		}
		if len(roles) != 3 {
			t.Fatalf("want proc/fuse/ticker FS workers, got %v", roles)
		}
		var cpuTicks, pssKiB uint64
		for _, process := range processes {
			cpuTicks += process.cpuTicks
			pssKiB += process.pssKiB
		}
		return processes, cpuTicks, pssKiB
	}
	first, before, _ := readGroup()
	time.Sleep(duration)
	last, after, pssKiB := readGroup()
	if len(first) != len(last) {
		t.Fatalf("FS worker set changed during idle window: before=%v after=%v", first, last)
	}
	for processPID := range first {
		if _, found := last[processPID]; !found {
			t.Fatalf("FS worker %d changed during idle window", processPID)
		}
	}
	return isolatedFSIdleSample{cpuMS: float64(after-before) * 1000 / float64(ticksPerSecond), pssKiB: pssKiB}
}

func testOCIRealFuseContainerd(t *testing.T, binDir string) {
	for _, name := range []string{"containerd", "ctr", "containerd-shim-runc-v2"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Fatalf("real containerd shim test requires %s: %v", name, err)
		}
	}
	probe := filepath.Join(binDir, "containerd-probe")
	compile := exec.Command("cc", "-static", "-O2", "-x", "c", "-o", probe, "-")
	compile.Stdin = strings.NewReader(ociContainerdProbe)
	if out, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("compile containerd probe: %v: %s", err, out)
	}
	work := t.TempDir()
	address := filepath.Join(work, "containerd.sock")
	logPath := filepath.Join(work, "containerd.log")
	log, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("containerd", "--address", address, "--root", filepath.Join(work, "root"), "--state", filepath.Join(work, "state"))
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		log.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(unix.SIGTERM)
		_ = cmd.Wait()
		_ = log.Close()
	})
	waitUntil(t, 10*time.Second, func() bool {
		return exec.Command("ctr", "--address", address, "version").Run() == nil
	}, func() string {
		data, _ := os.ReadFile(logPath)
		return string(data)
	})
	rootfs := filepath.Join(work, "rootfs")
	for _, dir := range []string{"bin", "proc", "sys", "dev", "proof-output"} {
		if err := os.MkdirAll(filepath.Join(rootfs, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	program, err := os.ReadFile(probe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootfs, "bin/probe"), program, 0755); err != nil {
		t.Fatal(err)
	}
	for i, runtimePath := range strings.Fields(os.Getenv("SYSRUNC_OCI_RUNTIMES")) {
		t.Run(filepath.Base(runtimePath), func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(binDir, "sysrunc-oci-runtime.runtime"), []byte(runtimePath+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			outputDir := t.TempDir()
			id := fmt.Sprintf("containerd-proof-%d-%d", i, time.Now().UnixNano())
			runtimeLog := filepath.Join(outputDir, "adapter.stderr")
			launcher := filepath.Join(outputDir, "runtime")
			if err := os.WriteFile(launcher, []byte(fmt.Sprintf("#!/bin/sh\nexec %q \"$@\" 2>>%q\n", filepath.Join(binDir, "sysrunc-oci-runtime"), runtimeLog)), 0755); err != nil {
				t.Fatal(err)
			}
			args := []string{"--address", address, "run", "--rm", "--rootfs", "--runc-binary", launcher, "--with-ns", "cgroup:",
				"--annotation", "sysrunc.io/fs=true", "--mount", "type=bind,src=" + outputDir + ",dst=/proof-output,options=rbind:rw",
				rootfs, id, "/bin/probe"}
			run := exec.Command("ctr", args...)
			run.Env = append(os.Environ(), "SYSRUNC_OCI_RUNTIME=")
			if out, err := run.CombinedOutput(); err != nil {
				logData, _ := os.ReadFile(logPath)
				runtimeErrors, _ := os.ReadFile(runtimeLog)
				t.Fatalf("containerd shim run: %v: %s\nadapter stderr:\n%s\ncontainerd log:\n%s", err, out, runtimeErrors, logData)
			}
			data, err := os.ReadFile(filepath.Join(outputDir, "result"))
			if err != nil || string(data) != "containerd-real-fuse-ok\n" {
				t.Fatalf("containerd shim missed real FUSE: data=%q err=%v", data, err)
			}
		})
	}
}

func testOCIRealSpecialRuntime(t *testing.T, binDir, probe, runtimeEnv string, fuseEnabled bool, fsLogPath string) {
	bundle := t.TempDir()
	if out, err := exec.Command("runc", "spec", "-b", bundle).CombinedOutput(); err != nil {
		t.Fatalf("generate OCI spec: %v: %s", err, out)
	}
	rootfs := filepath.Join(bundle, "rootfs")
	for _, dir := range []string{"", "proc", "sys", "dev", "proof-output", "var/lib/docker"} {
		if err := os.MkdirAll(filepath.Join(rootfs, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(rootfs, "var/lib/docker/seed.txt"), []byte("image-data\n"), 0644); err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(probe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootfs, "special-probe"), program, 0755); err != nil {
		t.Fatal(err)
	}
	outputDir := t.TempDir()
	pvcDir := t.TempDir()
	id := fmt.Sprintf("special-proof-%d", time.Now().UnixNano())
	sum := sha256.Sum256([]byte(id))
	handoffDir := "/run/sysrunc/rootfs-pvc-handoff"
	if err := os.MkdirAll(handoffDir, 0700); err != nil {
		t.Fatal(err)
	}
	handoffPath := filepath.Join(handoffDir, hex.EncodeToString(sum[:])+".json")
	handoff, err := json.Marshal(map[string]any{
		"version": 1, "snapshotKey": id, "podUID": "proof-pod", "containerName": "app",
		"volumeName": "rootfs", "pvcMountPath": pvcDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(handoffPath, handoff, 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(handoffPath) })
	configPath := filepath.Join(bundle, "config.json")
	config, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var spec specs.Spec
	if err := json.Unmarshal(config, &spec); err != nil {
		t.Fatal(err)
	}
	spec.Process.Args = []string{"/special-probe"}
	if fuseEnabled {
		spec.Process.Args = append(spec.Process.Args, "fs")
	}
	spec.Process.Terminal = false
	spec.Root.Readonly = true
	spec.Hooks = nil
	spec.Linux.Seccomp = nil
	spec.Annotations = map[string]string{
		"sysrunc.io/rootfs-rw-layer":       `[{"name":"app","volumeName":"rootfs","path":"containers/app","persistentSpecialMounts":true}]`,
		"io.kubernetes.cri.container-name": "app", "io.kubernetes.cri.sandbox-uid": "proof-pod",
	}
	if fuseEnabled {
		spec.Annotations["sysrunc.io/fs"] = "true"
	}
	spec.Mounts = append(spec.Mounts, specs.Mount{Destination: "/proof-output", Type: "bind", Source: outputDir, Options: []string{"rbind", "rw"}})
	config, err = json.Marshal(&spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, config, 0600); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(bundle, "state")
	command := func(args ...string) *exec.Cmd {
		cmd := exec.Command(filepath.Join(binDir, "sysrunc-oci-runtime"), append([]string{"--root", root}, args...)...)
		cmd.Env = append(os.Environ(), runtimeEnv)
		return cmd
	}
	t.Cleanup(func() { _ = command("delete", "--force", id).Run() })
	createLog, err := os.Create(filepath.Join(bundle, "create.log"))
	if err != nil {
		t.Fatal(err)
	}
	create := command("create", "-b", bundle, id)
	create.Stdout, create.Stderr = createLog, createLog
	err = create.Run()
	_ = createLog.Close()
	if err != nil {
		data, _ := os.ReadFile(filepath.Join(bundle, "create.log"))
		t.Fatalf("create special mount: %v: %s", err, data)
	}
	stateData, err := command("state", id).Output()
	if err != nil {
		t.Fatal(err)
	}
	var state specs.State
	if err := json.Unmarshal(stateData, &state); err != nil || state.Pid <= 0 {
		t.Fatalf("invalid state %s: %v", stateData, err)
	}
	mountinfo, err := os.ReadFile(fmt.Sprintf("/proc/%d/mountinfo", state.Pid))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(mountinfo, []byte(" /var/lib/docker ")) {
		t.Fatalf("special mount missing before start: %s", mountinfo)
	}
	if fuseEnabled && bytes.Count(mountinfo, []byte(" - fuse sysruncfs ")) != 14 {
		t.Fatal("FS mounts missing in combined FS and rootfs case")
	}
	startLog, err := os.Create(filepath.Join(bundle, "start.log"))
	if err != nil {
		t.Fatal(err)
	}
	start := command("start", id)
	start.Stdout, start.Stderr = startLog, startLog
	err = start.Run()
	_ = startLog.Close()
	if err != nil {
		data, _ := os.ReadFile(filepath.Join(bundle, "start.log"))
		t.Fatalf("start special mount: %v: %s", err, data)
	}
	waitUntil(t, 5*time.Second, func() bool {
		data, err := os.ReadFile(filepath.Join(outputDir, "result"))
		return err == nil && string(data) == "real-special-start-ok\n"
	}, func() string {
		data, _ := os.ReadFile(filepath.Join(outputDir, "result"))
		fsLog, _ := os.ReadFile(fsLogPath)
		return fmt.Sprintf("special init result: %q; FS log: %s", data, fsLog)
	})
	data, err := os.ReadFile(filepath.Join(pvcDir, "containers/app/special/var/lib/docker/created.txt"))
	if err != nil || string(data) != "persistent-data\n" {
		t.Fatalf("persistent special data: %q: %v", data, err)
	}
	if out, err := command("kill", id, "KILL").CombinedOutput(); err != nil {
		t.Fatalf("stop first container: %v: %s", err, out)
	}
	var lastState []byte
	waitUntil(t, 5*time.Second, func() bool {
		lastState, err = command("state", id).Output()
		if err != nil {
			return false
		}
		var stopped specs.State
		return json.Unmarshal(lastState, &stopped) == nil && stopped.Status == specs.StateStopped
	}, func() string { return fmt.Sprintf("first container did not stop: state=%s err=%v", lastState, err) })
	if out, err := command("delete", "--force", id).CombinedOutput(); err != nil {
		t.Fatalf("delete first container: %v: %s", err, out)
	}
	secondID := id + "-again"
	secondSum := sha256.Sum256([]byte(secondID))
	secondHandoffPath := filepath.Join(handoffDir, hex.EncodeToString(secondSum[:])+".json")
	secondHandoff, err := json.Marshal(map[string]any{
		"version": 1, "snapshotKey": secondID, "podUID": "proof-pod", "containerName": "app",
		"volumeName": "rootfs", "pvcMountPath": pvcDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secondHandoffPath, secondHandoff, 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = command("delete", "--force", secondID).Run()
		_ = os.Remove(secondHandoffPath)
	})
	prepared, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(prepared, &spec); err != nil {
		t.Fatal(err)
	}
	spec.Process.Args = append(spec.Process.Args, "verify")
	prepared, err = json.Marshal(&spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, prepared, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(outputDir, "result")); err != nil {
		t.Fatal(err)
	}
	secondLog, err := os.Create(filepath.Join(bundle, "second-create.log"))
	if err != nil {
		t.Fatal(err)
	}
	secondCreate := command("create", "-b", bundle, secondID)
	secondCreate.Stdout, secondCreate.Stderr = secondLog, secondLog
	err = secondCreate.Run()
	_ = secondLog.Close()
	if err != nil {
		output, _ := os.ReadFile(filepath.Join(bundle, "second-create.log"))
		t.Fatalf("recreate with same PVC: %v: %s", err, output)
	}
	secondStartLog, err := os.Create(filepath.Join(bundle, "second-start.log"))
	if err != nil {
		t.Fatal(err)
	}
	secondStart := command("start", secondID)
	secondStart.Stdout, secondStart.Stderr = secondStartLog, secondStartLog
	err = secondStart.Run()
	_ = secondStartLog.Close()
	if err != nil {
		output, _ := os.ReadFile(filepath.Join(bundle, "second-start.log"))
		t.Fatalf("restart with persistent PVC: %v: %s", err, output)
	}
	waitUntil(t, 5*time.Second, func() bool {
		result, err := os.ReadFile(filepath.Join(outputDir, "result"))
		return err == nil && string(result) == "real-special-start-ok\n"
	}, func() string { return "recreated app did not read persistent PVC data" })
}

func testOCIRealFuseRuntime(t *testing.T, binDir, probe, runtimeEnv, security, mode string) {
	testOCIRealFuseRuntimeWithIdle(t, binDir, probe, runtimeEnv, security, mode, nil)
}

func testOCIRealFuseRuntimeWithIdle(t *testing.T, binDir, probe, runtimeEnv, security, mode string, idle func(*testing.T)) {
	bundle := t.TempDir()
	generate := exec.Command("runc", "spec", "-b", bundle)
	if out, err := generate.CombinedOutput(); err != nil {
		t.Fatalf("generate OCI spec: %v: %s", err, out)
	}
	rootfs := filepath.Join(bundle, "rootfs")
	for _, dir := range []string{"", "proc", "sys", "dev", "proof-output"} {
		if err := os.MkdirAll(filepath.Join(rootfs, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	program, err := os.ReadFile(probe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootfs, "probe"), program, 0755); err != nil {
		t.Fatal(err)
	}
	outputDir := t.TempDir()
	configPath := filepath.Join(bundle, "config.json")
	config, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var spec specs.Spec
	if err := json.Unmarshal(config, &spec); err != nil {
		t.Fatal(err)
	}
	spec.Process.Args = []string{"/probe"}
	if strings.HasPrefix(mode, "run-foreground") {
		spec.Process.Args = append(spec.Process.Args, "foreground")
		if mode == "run-foreground-exit" {
			spec.Process.Args[1] = "foreground-exit"
		} else if mode == "run-foreground-signal" {
			spec.Process.Args[1] = "foreground-signal"
		} else if mode == "run-foreground-fd" {
			spec.Process.Args[1] = "foreground-fd"
		} else if mode == "run-foreground-tty" {
			spec.Process.Args[1] = "foreground-tty"
		} else if mode == "run-foreground-sysctl" {
			spec.Process.Args[1] = "foreground-sysctl"
		} else if mode == "run-foreground-sysfs" {
			spec.Process.Args[1] = "foreground-sysfs"
		} else if mode == "run-foreground-sysfs-passthrough" {
			spec.Process.Args[1] = "foreground-sysfs-passthrough"
		} else if mode == "run-foreground-offset" {
			spec.Process.Args[1] = "foreground-offset"
		} else if mode == "run-foreground-nonblock" {
			spec.Process.Args[1] = "foreground-nonblock"
		} else if mode == "run-foreground-journald" {
			spec.Process.Args[1] = "foreground-journald"
		}
	}
	spec.Process.Terminal = mode == "run-foreground-tty"
	spec.Root.Readonly = true
	spec.Hooks = nil
	spec.Annotations = map[string]string{"sysrunc.io/fs": "true"}
	if security == "nested-system" {
		// 映射后的 root 需要穿过 Go 测试创建的宿主临时目录。
		for _, path := range []string{bundle, filepath.Dir(bundle), filepath.Dir(outputDir)} {
			if err := os.Chmod(path, 0711); err != nil {
				t.Fatal(err)
			}
		}
		spec.Annotations["sysrunc.io/fs"] = "true"
		spec.Linux.Namespaces = append(spec.Linux.Namespaces, specs.LinuxNamespace{Type: specs.UserNamespace})
		spec.Linux.UIDMappings = []specs.LinuxIDMapping{{ContainerID: 0, HostID: 100000, Size: 65536}}
		spec.Linux.GIDMappings = []specs.LinuxIDMapping{{ContainerID: 0, HostID: 100000, Size: 65536}}
		// The fixture explicitly owns its files in the isolated namespace.
		if err := filepath.Walk(rootfs, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			return os.Lchown(path, 100000, 100000)
		}); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(outputDir, 100000, 100000); err != nil {
			t.Fatal(err)
		}

	}
	spec.Linux.Seccomp = nil
	hasNetworkNS := false
	for _, ns := range spec.Linux.Namespaces {
		if ns.Type == specs.NetworkNamespace {
			hasNetworkNS = true
		}
	}
	if !hasNetworkNS {
		spec.Linux.Namespaces = append(spec.Linux.Namespaces, specs.LinuxNamespace{Type: specs.NetworkNamespace})
	}
	if mode == "run-foreground-sysctl" {
		spec.Linux.Sysctl = map[string]string{"net.core.somaxconn": "2048"}
	}
	spec.Mounts = append(spec.Mounts, specs.Mount{Destination: "/proof-output", Type: "bind", Source: outputDir, Options: []string{"rbind", "rw"}})
	config, err = json.Marshal(&spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, config, 0600); err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprintf("fuse-proof-%d", time.Now().UnixNano())
	root := filepath.Join(bundle, "state")
	command := func(args ...string) *exec.Cmd {
		cmd := exec.Command(filepath.Join(binDir, "sysrunc-oci-runtime"), append([]string{"--root", root}, args...)...)
		cmd.Env = append(os.Environ(), runtimeEnv)
		return cmd
	}
	var preservedFile *os.File
	runLogged := func(args ...string) error {
		logPath := filepath.Join(bundle, args[0]+".log")
		log, err := os.Create(logPath)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, filepath.Join(binDir, "sysrunc-oci-runtime"), append([]string{"--root", root}, args...)...)
		cmd.Env = append(os.Environ(), runtimeEnv)
		cmd.Stdout, cmd.Stderr = log, log
		if preservedFile != nil {
			cmd.ExtraFiles = []*os.File{preservedFile}
		}
		err = cmd.Run()
		_ = log.Close()
		if err != nil {
			output, _ := os.ReadFile(logPath)
			return fmt.Errorf("%s: %w: %s", args[0], err, output)
		}
		return nil
	}
	t.Cleanup(func() { _ = command("delete", "--force", id).Run() })
	createArgs := []string{"create", "-b", bundle, id}
	if mode == "run-detached" {
		createArgs = []string{"run", "-d", "-b", bundle, id}
	} else if strings.HasPrefix(mode, "run-foreground") {
		createArgs = []string{"run", "--keep", "-b", bundle, id}
		if mode == "run-foreground-cleanup" || mode == "run-foreground-signal" {
			createArgs = []string{"run", "-b", bundle, id}
		} else if mode == "run-foreground-fd" {
			createArgs = []string{"run", "--keep", "--preserve-fds=1", "-b", bundle, id}
		}
	}
	var consoleListener *net.UnixListener
	var consoleResult chan consoleFDResult
	if mode == "run-foreground-tty" {
		consolePath := filepath.Join(bundle, "console.sock")
		consoleListener, err = net.ListenUnix("unix", &net.UnixAddr{Name: consolePath, Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}
		defer consoleListener.Close()
		consoleResult = make(chan consoleFDResult, 1)
		go receiveConsoleFD(consoleListener, consoleResult)
		createArgs = []string{"run", "--keep", "--console-socket", consolePath, "-b", bundle, id}
	}
	if mode == "run-foreground-fd" {
		preservedFile, err = os.CreateTemp(bundle, "preserved-fd-")
		if err != nil {
			t.Fatal(err)
		}
		defer preservedFile.Close()
		if _, err := preservedFile.WriteString("inherited-fd-ok"); err != nil {
			t.Fatal(err)
		}
		if _, err := preservedFile.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
	}
	if mode == "run-foreground-signal" {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, filepath.Join(binDir, "sysrunc-oci-runtime"), append([]string{"--root", root}, createArgs...)...)
		cmd.Env = append(os.Environ(), runtimeEnv)
		logPath := filepath.Join(bundle, "run.log")
		log, err := os.Create(logPath)
		if err != nil {
			t.Fatal(err)
		}
		defer log.Close()
		cmd.Stdout, cmd.Stderr = log, log
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, 5*time.Second, func() bool {
			data, err := os.ReadFile(filepath.Join(outputDir, "result"))
			return err == nil && string(data) == "real-fuse-start-ok\n"
		}, func() string { return "foreground signal probe did not start" })
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Wait(); err == nil || !strings.Contains(err.Error(), "exit status 143") {
			output, _ := os.ReadFile(logPath)
			t.Fatalf("foreground signal exit: %v, log: %s", err, output)
		}
		if _, err := command("state", id).Output(); err == nil {
			t.Fatal("signaled foreground container was not deleted")
		}
		return
	}
	if mode == "run-foreground-tty" {
		runResult := make(chan error, 1)
		go func() { runResult <- runLogged(createArgs...) }()
		select {
		case received := <-consoleResult:
			if received.err != nil {
				t.Fatalf("receive OCI console: %v", received.err)
			}
			defer received.file.Close()
			if err := readConsoleUntil(received.file, "real-fuse-tty-ok", 3*time.Second); err != nil {
				t.Fatal(err)
			}
			if err := unix.IoctlSetWinsize(int(received.file.Fd()), unix.TIOCSWINSZ,
				&unix.Winsize{Row: 40, Col: 100}); err != nil {
				t.Fatalf("resize OCI console: %v", err)
			}
			if _, err := received.file.WriteString("tty-input-ok\n"); err != nil {
				t.Fatalf("write OCI console input: %v", err)
			}
			if err := readConsoleUntil(received.file, "real-fuse-tty-io-ok", 3*time.Second); err != nil {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("OCI console socket did not receive a PTY")
		}
		err = <-runResult
	} else {
		err = runLogged(createArgs...)
	}
	if mode == "run-foreground-exit" {
		if err == nil || !strings.Contains(err.Error(), "exit status 42") {
			t.Fatalf("foreground container exit code: %v", err)
		}
	} else if err != nil {
		t.Fatalf("create and mount: %v", err)
	}
	if strings.HasPrefix(mode, "run-foreground") {
		data, err := os.ReadFile(filepath.Join(outputDir, "result"))
		if err != nil || string(data) != "real-fuse-start-ok\n" {
			t.Fatalf("foreground run did not read FUSE before exit: data=%q err=%v", data, err)
		}
		_, stateErr := command("state", id).Output()
		if (stateErr == nil) == (mode == "run-foreground-cleanup") {
			t.Fatalf("foreground container retention: mode=%s stateErr=%v", mode, stateErr)
		}
		return
	}
	stateData, err := command("state", id).Output()
	if err != nil {
		t.Fatal(err)
	}
	var state specs.State
	if err := json.Unmarshal(stateData, &state); err != nil || state.Pid <= 0 {
		t.Fatalf("invalid created state %s: %v", stateData, err)
	}
	mountinfo, err := os.ReadFile(fmt.Sprintf("/proc/%d/mountinfo", state.Pid))
	if err != nil {
		t.Fatal(err)
	}
	if count := bytes.Count(mountinfo, []byte(" - fuse sysruncfs ")); count != 14 || !bytes.Contains(mountinfo, []byte(" /proc/cpuinfo ro,")) {
		t.Fatalf("after %s: want 14 read-only FUSE mounts, got %d: %s", mode, count, mountinfo)
	}
	if mode == "create" {
		startTime, err := oci.ProcessStartTime(state.Pid)
		if err != nil {
			t.Fatal(err)
		}
		mount := &pb.MountRequest{Id: id, InitPid: int32(state.Pid), InitStartTime: startTime, FuseEnabled: true}
		if err := grpc.SendContainerMount(mount); err != nil {
			t.Fatalf("retry FUSE mount: %v", err)
		}
		mount.RootReadonly = true
		if err := grpc.SendContainerMount(mount); err != nil {
			t.Fatalf("retry read-only FUSE mount: %v", err)
		}
		retriedMounts, err := os.ReadFile(fmt.Sprintf("/proc/%d/mountinfo", state.Pid))
		if err != nil || bytes.Count(retriedMounts, []byte(" - fuse sysruncfs ")) != 14 {
			t.Fatalf("FUSE retry stacked mounts: count=%d err=%v", bytes.Count(retriedMounts, []byte(" - fuse sysruncfs ")), err)
		}
		if err := runLogged("start", id); err != nil {
			t.Fatalf("start: %v", err)
		}
	}
	resultPath := filepath.Join(outputDir, "result")
	waitUntil(t, 5*time.Second, func() bool {
		data, err := os.ReadFile(resultPath)
		return err == nil && string(data) == "real-fuse-start-ok\n"
	}, func() string {
		data, _ := os.ReadFile(resultPath)
		return fmt.Sprintf("immediate init probe result: %q", data)
	})
	if out, err := command("exec", id, "/probe", "exec").CombinedOutput(); err != nil || !bytes.Contains(out, []byte("real-fuse-exec-ok")) {
		t.Fatalf("exec probe: %v: %s", err, out)
	}
	if idle != nil {
		idle(t)
		finalData, err := command("state", id).Output()
		if err != nil {
			t.Fatalf("container exited during idle sampling: %v", err)
		}
		var final specs.State
		if err := json.Unmarshal(finalData, &final); err != nil || final.Status != specs.StateRunning || final.Pid != state.Pid {
			t.Fatalf("container changed during idle sampling: before=%+v after=%s err=%v", state, finalData, err)
		}
		finalMounts, err := os.ReadFile(fmt.Sprintf("/proc/%d/mountinfo", final.Pid))
		if err != nil || bytes.Count(finalMounts, []byte(" - fuse sysruncfs ")) != 14 {
			t.Fatalf("container FUSE mounts changed during idle sampling: count=%d err=%v", bytes.Count(finalMounts, []byte(" - fuse sysruncfs ")), err)
		}
	}
}

type consoleFDResult struct {
	file *os.File
	err  error
}

func readConsoleUntil(file *os.File, marker string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var output bytes.Buffer
	for time.Now().Before(deadline) {
		remaining := time.Until(deadline)
		poll := []unix.PollFd{{Fd: int32(file.Fd()), Events: unix.POLLIN}}
		n, err := unix.Poll(poll, int(remaining.Milliseconds()))
		if err != nil {
			return fmt.Errorf("poll OCI console: %w", err)
		}
		if n == 0 {
			break
		}
		chunk := make([]byte, 256)
		n, err = file.Read(chunk)
		if n > 0 {
			output.Write(chunk[:n])
			if bytes.Contains(output.Bytes(), []byte(marker)) {
				return nil
			}
		}
		if err != nil {
			return fmt.Errorf("read OCI console before %q: %w; output=%q", marker, err, output.String())
		}
	}
	return fmt.Errorf("OCI console did not print %q within %s: output=%q", marker, timeout, output.String())
}

func receiveConsoleFD(listener *net.UnixListener, result chan<- consoleFDResult) {
	conn, err := listener.AcceptUnix()
	if err != nil {
		result <- consoleFDResult{err: err}
		return
	}
	defer conn.Close()
	data := make([]byte, 1)
	control := make([]byte, unix.CmsgSpace(4))
	_, controlSize, _, _, err := conn.ReadMsgUnix(data, control)
	if err != nil {
		result <- consoleFDResult{err: err}
		return
	}
	messages, err := unix.ParseSocketControlMessage(control[:controlSize])
	if err != nil {
		result <- consoleFDResult{err: err}
		return
	}
	for _, message := range messages {
		fds, err := unix.ParseUnixRights(&message)
		if err != nil {
			continue
		}
		if len(fds) == 1 {
			result <- consoleFDResult{file: os.NewFile(uintptr(fds[0]), "oci-console")}
			return
		}
	}
	result <- consoleFDResult{err: fmt.Errorf("OCI console socket sent no PTY descriptor")}
}

func waitUntil(t *testing.T, timeout time.Duration, ready func() bool, diagnostics func() string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatal(diagnostics())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

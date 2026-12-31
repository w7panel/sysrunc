package linuxUtils

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const shmProbeArg = "--sysrunc-internal-shm-sysctl-probe"

func init() {
	if len(os.Args) != 2 || os.Args[1] != shmProbeArg {
		return
	}
	// 探针只尝试打开文件，不写入 sysctl。IPC namespace 已由 exec 创建。
	for _, name := range []string{"shmmni", "shmmax", "shmall"} {
		f, err := os.OpenFile("/proc/sys/kernel/"+name, os.O_RDWR, 0)
		if err != nil {
			os.Exit(2)
		}
		f.Close()
	}
	os.Exit(0)
}

func runShmSysctlProbe() (bool, error) {
	// 不在多线程 Go 进程中 raw clone 后继续运行 Go 回调；由 os/exec
	// 创建命名空间并重新执行程序，避免继承运行时锁而卡住 FS 启动。
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/proc/self/exe", shmProbeArg)
	cmd.Dir = "/"
	cmd.Env = []string{"GOMAXPROCS=1"}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:                 unix.CLONE_NEWUSER | unix.CLONE_NEWNS | unix.CLONE_NEWIPC,
		UidMappings:                []syscall.SysProcIDMap{{ContainerID: 0, HostID: 165536, Size: 65536}},
		GidMappings:                []syscall.SysProcIDMap{{ContainerID: 0, HostID: 165536, Size: 65536}},
		GidMappingsEnableSetgroups: false,
		Credential:                 &syscall.Credential{Uid: 0, Gid: 0, NoSetGroups: true},
		Pdeathsig:                  syscall.SIGKILL,
	}
	err := cmd.Run()
	if ctx.Err() != nil {
		return false, fmt.Errorf("shm sysctl namespace probe: %w", ctx.Err())
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 2 {
		return false, nil
	}
	return err == nil, err
}

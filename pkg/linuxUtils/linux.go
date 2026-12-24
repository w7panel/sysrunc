//
// Copyright 2020 - 2023 Nestybox, Inc.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//    https://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package linuxUtils

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	specs "github.com/opencontainers/runtime-spec/specs-go"
	"github.com/sirupsen/logrus"
	"golang.org/x/sys/unix"
	setxid "gopkg.in/hlandau/service.v1/daemon/setuid"
)

func GetKernelRelease() (string, error) {

	var utsname unix.Utsname

	if err := unix.Uname(&utsname); err != nil {
		return "", fmt.Errorf("uname: %v", err)
	}

	n := bytes.IndexByte(utsname.Release[:], 0)

	return string(utsname.Release[:n]), nil
}

// Compares the given kernel version versus the current kernel version. Returns
// 0 if versions are equal, 1 if the current kernel has higher version than the
// given one, -1 otherwise.
func KernelCurrentVersionCmp(k1Major, k1Minor int) (int, error) {

	rel, err := GetKernelRelease()
	if err != nil {
		return 0, err
	}

	splits := strings.SplitN(rel, ".", -1)
	if len(splits) < 2 {
		return 0, fmt.Errorf("failed to parse kernel release %v", rel)
	}

	k2Major, err := strconv.Atoi(splits[0])
	if err != nil {
		return 0, fmt.Errorf("failed to parse kernel release %v", rel)
	}

	k2Minor, err := strconv.Atoi(splits[1])
	if err != nil {
		return 0, fmt.Errorf("failed to parse kernel release %v", rel)
	}

	if k2Major > k1Major {
		return 1, nil
	} else if k2Major == k1Major {
		if k2Minor > k1Minor {
			return 1, nil
		} else if k2Minor == k1Minor {
			return 0, nil
		}
	}

	return -1, nil
}

// CreateUsernsProcess forks the current process into a new Linux
// user-namespace, using the given the ID mapping (common to both uid and
// gid). Returns the pid of the new process and a "kill" function (so that the
// caller can kill the child when desired). The new process executes the given
// function.
//
// NOTE: adapted from github.com/containers/storage/drivers/overlay
func CreateUsernsProcess(idMap *specs.LinuxIDMapping, execFunc func(), cwd string, newMountNs bool, newIpcNs bool) (int, func(), error) {

	currCwd, err := os.Getwd()
	if err != nil {
		return 0, nil, err
	}

	if err := os.Chdir(cwd); err != nil {
		return 0, nil, err
	}
	defer os.Chdir(currCwd)

	flags := unix.CLONE_NEWUSER | uintptr(unix.SIGCHLD)
	if newMountNs {
		flags = flags | unix.CLONE_NEWNS
	}
	if newIpcNs {
		flags = flags | unix.CLONE_NEWIPC
	}

	pid, _, err2 := syscall.Syscall6(uintptr(unix.SYS_CLONE), flags, 0, 0, 0, 0, 0)
	if err2 != 0 {
		return -1, nil, err2
	}

	if pid == 0 {
		// We are in the child; if our parent dies, ask the kernel to kill us
		unix.Prctl(unix.PR_SET_PDEATHSIG, uintptr(unix.SIGKILL), 0, 0, 0)

		// Wait for the parent to do the user-ns uid & gid mappings (and timeout in 3 secs)
		readIDMapFile := func(fname string) (*specs.LinuxIDMapping, error) {
			data, err := os.ReadFile(fname)
			if err != nil {
				return nil, err
			}
			fields := strings.Fields(string(data))
			if len(fields) < 3 {
				return nil, errors.New("invalid mapping")
			}
			containerID, _ := strconv.Atoi(fields[0])
			hostID, _ := strconv.Atoi(fields[1])
			size, _ := strconv.Atoi(fields[2])

			return &specs.LinuxIDMapping{
				ContainerID: uint32(containerID),
				HostID:      uint32(hostID),
				Size:        uint32(size),
			}, nil
		}

		mapFiles := []string{"uid_map", "gid_map"}
		foundMapping := false

		for _, f := range mapFiles {
			for i := 0; i < 30; i++ {
				m, err := readIDMapFile(fmt.Sprintf("/proc/self/%s", f))
				if err != nil {
					continue
				}
				if m.ContainerID == idMap.ContainerID &&
					m.HostID == idMap.HostID &&
					m.Size == idMap.Size {
					foundMapping = true
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			if !foundMapping {
				os.Exit(1)
			}
		}

		// Now execute the function we were given
		execFunc()
	}

	childKillFunc := func() {
		unix.Kill(int(pid), unix.SIGKILL)
	}

	// Write the user-ns mappings (the child is waiting for them)
	writeMapping := func(fname string, idmap *specs.LinuxIDMapping) error {
		mapping := fmt.Sprintf("%d %d %d\n", idmap.ContainerID, idmap.HostID, idmap.Size)
		return os.WriteFile(fmt.Sprintf("/proc/%d/%s", pid, fname), []byte(mapping), 0600)
	}

	if err := writeMapping("uid_map", idMap); err != nil {
		childKillFunc()
		return -1, nil, err
	}

	if err := writeMapping("gid_map", idMap); err != nil {
		childKillFunc()
		return -1, nil, err
	}

	return int(pid), childKillFunc, nil
}

// ShmSysctlUserNamespaced checks if /proc/sys/kernel/shm* sysctls can be
// written to from within a user-ns empirically (by running an experiment).
// Support for such namespacing was added in upstream kernel 6.9 (commit
// 50ec499b9a43) but other distros (e.g., Ubuntu) may have backported to earlier
// versions so just checking for the kernel version is not sufficient.
func ShmSysctlUserNamespaced() (bool, error) {
	logrus.Debugf("Running /proc/sys/kernel/shm* sysctl namespacing check on host.")

	currCwd, err := os.Getwd()
	if err != nil {
		return false, err
	}

	// This is the function that will check if /proc/sys/kernel/shm* sysctls are
	// namespaced and can be written to.
	execFunc := func() {
		logrus.Debugf("- shm ns check: execFunc: lock OS thread")
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		// Make ourselves root within the user ns
		logrus.Debugf("- shm ns check: execFunc: setresuid")
		if err := setxid.Setresuid(0, 0, 0); err != nil {
			logrus.Debugf("- shiftfs check: execFunc: failed: %v", err)
			os.Exit(1)
		}
		logrus.Debugf("- shm ns check: execFunc: setresgid")
		if err := setxid.Setresgid(0, 0, 0); err != nil {
			logrus.Debugf("- shm ns check: execFunc: failed: %v", err)
			os.Exit(1)
		}

		// Try opening the /proc/sys/kernel/shm* files for read-write access;
		// failure to do so means the sysctl is not accesible from a user-ns.
		sysctls := []string{
			"/proc/sys/kernel/shmmni",
			"/proc/sys/kernel/shmmax",
			"/proc/sys/kernel/shmall",
		}
		for _, sysctl := range sysctls {
			f, err := os.OpenFile(sysctl, os.O_RDWR, 0o644)
			if err != nil {
				if errors.Is(err, syscall.EPERM) {
					logrus.Debugf("- shm ns check: execFunc: sysctl %s is not writeable from user-ns (EPERM)", sysctl)
				} else {
					logrus.Debugf("- shm ns check: execFunc: failed to open %s for writes: %v", sysctl, err)
				}
				os.Exit(2)
			}
			f.Close()
		}

		logrus.Debugf("- shm ns check: execFunc: success")
		os.Exit(0)
	}

	// Fork the child process into a new user-ns and ipc namespaces and run the
	// test func.
	idmap := &specs.LinuxIDMapping{
		ContainerID: 0,
		HostID:      uint32(165536),
		Size:        65536,
	}

	pid, _, err := CreateUsernsProcess(idmap, execFunc, currCwd, true, true)
	if err != nil {
		return false, err
	}

	logrus.Debugf("- shm ns check: spawning child process (%d) into user-ns and ipc ns", pid)

	// Wait for the child process to exit
	var wstatus syscall.WaitStatus
	var rusage syscall.Rusage

	_, err = syscall.Wait4(pid, &wstatus, 0, &rusage)
	if err != nil {
		return false, err
	}

	if !wstatus.Exited() {
		logrus.Debugf("- shm ns check: child process (%d) did not exit normally", pid)
		return false, fmt.Errorf("child process did not exit normally")
	}

	exitStatus := wstatus.ExitStatus()

	if exitStatus != 0 {
		logrus.Debugf("- shm ns check: child process failed (exit status = %d)", exitStatus)
		return false, nil
	}

	logrus.Debugf("- shm ns check: passed")
	return true, nil
}

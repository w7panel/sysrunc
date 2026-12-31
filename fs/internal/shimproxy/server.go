package shimproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

type Server struct {
	listener *net.UnixListener
	allowed  func(int) bool
	spawn    func(context.Context, int, Request) Response
	closed   sync.Once
}

// Start exposes the host proxy socket. The parent directory remains root-only; the socket itself is
// world-connectable because the outer container root has a shifted host UID.
// Every request is checked against a registered outer container and its peer
// credentials before any process is started.
func Start(allowed func(int) bool) (*Server, error) {
	if allowed == nil {
		return nil, fmt.Errorf("shim proxy requires peer validation")
	}
	if err := os.MkdirAll(filepath.Dir(SocketDir), 0o700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(SocketDir, 0o711); err != nil {
		return nil, err
	}
	if err := os.Remove(SocketPath); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	listener, err := net.ListenUnix("unixpacket", &net.UnixAddr{Name: SocketPath, Net: "unixpacket"})
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(SocketPath, 0o666); err != nil {
		_ = listener.Close()
		return nil, err
	}
	s := &Server{listener: listener, allowed: allowed, spawn: spawnShim}
	go s.accept()
	return s, nil
}

func (s *Server) Close() error {
	var err error
	s.closed.Do(func() {
		err = s.listener.Close()
		_ = os.Remove(SocketPath)
	})
	return err
}

func (s *Server) accept() {
	for {
		conn, err := s.listener.AcceptUnix()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *Server) handle(conn *net.UnixConn) {
	defer conn.Close()
	_ = conn.SetDeadline(Deadline())
	peer, err := peerCredentials(conn)
	if err != nil || peer.Pid <= 0 || !s.allowed(int(peer.Pid)) {
		_ = writeResponse(conn, Response{Error: "peer is not a registered outer FS container process", ExitCode: 1})
		return
	}
	packet := make([]byte, MaxPacket)
	oob := make([]byte, unix.CmsgSpace(4))
	n, oobn, flags, _, err := conn.ReadMsgUnix(packet, oob)
	if err != nil || flags&(unix.MSG_TRUNC|unix.MSG_CTRUNC) != 0 {
		_ = writeResponse(conn, Response{Error: "invalid shim proxy packet", ExitCode: 1})
		return
	}
	dir, err := bundleFD(oob[:oobn])
	if err != nil {
		_ = writeResponse(conn, Response{Error: err.Error(), ExitCode: 1})
		return
	}
	defer dir.Close()
	var request Request
	if err := json.Unmarshal(packet[:n], &request); err != nil {
		_ = writeResponse(conn, Response{Error: "decode shim proxy request: " + err.Error(), ExitCode: 1})
		return
	}
	if err := validateRequest(int(peer.Pid), dir, request); err != nil {
		_ = writeResponse(conn, Response{Error: err.Error(), ExitCode: 1})
		return
	}
	ctx, cancel := context.WithDeadline(context.Background(), Deadline())
	defer cancel()
	_ = writeResponse(conn, s.spawn(ctx, int(peer.Pid), request))
}

func peerCredentials(conn *net.UnixConn) (*unix.Ucred, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return nil, err
	}
	var cred *unix.Ucred
	var socketErr error
	if err := raw.Control(func(fd uintptr) {
		cred, socketErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return nil, err
	}
	return cred, socketErr
}

func bundleFD(oob []byte) (*os.File, error) {
	messages, err := unix.ParseSocketControlMessage(oob)
	if err != nil || len(messages) != 1 {
		return nil, fmt.Errorf("shim bundle FD is required")
	}
	fds, err := unix.ParseUnixRights(&messages[0])
	if err != nil || len(fds) != 1 {
		for _, fd := range fds {
			_ = unix.Close(fd)
		}
		return nil, fmt.Errorf("exactly one shim bundle FD is required")
	}
	return os.NewFile(uintptr(fds[0]), "shim-bundle"), nil
}

func validateRequest(peerPID int, dir *os.File, request Request) error {
	if request.Version != Version || len(request.Options) > MaxOptions {
		return fmt.Errorf("unsupported shim proxy request")
	}
	if _, err := ValidateStart(request.Args, request.Cwd); err != nil {
		return err
	}
	var dirStat, pathStat unix.Stat_t
	if err := unix.Fstat(int(dir.Fd()), &dirStat); err != nil {
		return err
	}
	peerPath := filepath.Join("/proc", strconv.Itoa(peerPID), "root", request.Cwd)
	if err := unix.Stat(peerPath, &pathStat); err != nil || dirStat.Dev != pathStat.Dev || dirStat.Ino != pathStat.Ino {
		return fmt.Errorf("shim bundle FD does not match the peer task path")
	}
	spec, err := ReadBundleSpec(dir)
	if err != nil || spec.Annotations["sysrunc.io/fs"] != "true" {
		return fmt.Errorf("shim bundle is not an inner FS Pod")
	}
	for key, value := range request.Env {
		switch key {
		case "TTRPC_ADDRESS", "GRPC_ADDRESS", "NAMESPACE", "MAX_SHIM_VERSION", "SCHED_CORE":
		default:
			return fmt.Errorf("unsupported shim environment key %q", key)
		}
		if len(value) > 4096 || strings.ContainsRune(value, '\x00') {
			return fmt.Errorf("invalid shim environment value")
		}
	}
	return nil
}

func writeResponse(conn *net.UnixConn, response Response) error {
	data, err := json.Marshal(response)
	if err != nil {
		return err
	}
	if len(data) > MaxPacket {
		data, _ = json.Marshal(Response{Error: "shim proxy response exceeds limit", ExitCode: 1})
	}
	_, _, err = conn.WriteMsgUnix(data, nil, nil)
	return err
}

func spawnShim(ctx context.Context, peerPID int, request Request) Response {
	self, err := os.Executable()
	if err != nil {
		return Response{Error: err.Error(), ExitCode: 1}
	}
	args := append([]string{"--shim-spawn", strconv.Itoa(peerPID), request.Cwd}, request.Args...)
	cmd := exec.CommandContext(ctx, self, args...)
	cmd.Stdin = bytes.NewReader(request.Options)
	cmd.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "GOMAXPROCS=2"}
	for _, key := range []string{"TTRPC_ADDRESS", "GRPC_ADDRESS", "NAMESPACE", "MAX_SHIM_VERSION", "SCHED_CORE"} {
		if value, ok := request.Env[key]; ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	response := Response{Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}
	if err != nil {
		response.ExitCode = 1
		if exit, ok := err.(*exec.ExitError); ok {
			response.ExitCode = exit.ExitCode()
		}
		response.Error = err.Error()
	}
	return response
}

// RunSpawn is entered in a fresh host process. It moves the upstream shim
// outside sysrunc-shim-proxy.service's cgroup before joining the inner node namespaces.
// Existing shims therefore survive an FS service restart and keep reaping
// their own container processes.
func RunSpawn(args []string) error {
	if len(args) < 3 {
		return fmt.Errorf("missing shim spawn arguments")
	}
	pid, err := strconv.Atoi(args[0])
	if err != nil || pid <= 0 {
		return fmt.Errorf("invalid shim target PID")
	}
	if _, err := ValidateStart(args[2:], args[1]); err != nil {
		return err
	}
	// The shim must remain inside the delegated outer container cgroup so
	// upstream runc can populate its nested Pod cgroups. Moving the launcher
	// here does not copy the outer process's seccomp filter and also keeps it
	// outside sysrunc-shim-proxy.service for proxy restart survival.
	peerCgroup, err := cgroupPath(pid)
	if err != nil || !strings.HasPrefix(peerCgroup, "/kubepods") || strings.Contains(peerCgroup, "..") {
		return fmt.Errorf("invalid outer shim cgroup %q: %v", peerCgroup, err)
	}
	cgroup := filepath.Join("/sys/fs/cgroup", strings.TrimPrefix(peerCgroup, "/"))
	if err := os.WriteFile(filepath.Join(cgroup, "cgroup.procs"), []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		return fmt.Errorf("move shim launcher to outer container cgroup: %w", err)
	}
	// nsenter forks when entering a PID namespace. Executing the shim as its
	// direct child would leave the shim with PPid 0 inside that namespace;
	// containerd's shim launcher reads its parent's oom_score_adj and fails.
	// Keep a shell alive in the target PID namespace while it waits for start.
	command := []string{"/usr/bin/nsenter", "-t", strconv.Itoa(pid), "-U", "-m", "-u", "-i", "-n", "-p", "-C", "-r", "--wdns=" + args[1], "--", "/bin/sh", "-c", `/bin/containerd-shim-runc-v2 "$@"; rc=$?; exit "$rc"`, "shim-proxy"}
	command = append(command, args[2:]...)
	return unix.Exec(command[0], command, os.Environ())
}

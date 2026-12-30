// sysrunc-oci-shim is an opt-in launcher for the unmodified runc v2 shim.
// It asks the outer FS to start an inner FS Pod's shim before that shim can
// inherit the outer Pod's seccomp filter. Other shim invocations exec upstream.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"syscall"

	"github.com/w7panel/sysrunc/fs/internal/shimproxy"
	"golang.org/x/sys/unix"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	upstream := os.Getenv("SYSRUNC_UPSTREAM_SHIM")
	if upstream == "" {
		upstream = "/bin/containerd-shim-runc-v2"
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	resolvedUpstream, err := filepath.EvalSymlinks(upstream)
	if err != nil {
		return fmt.Errorf("resolve upstream shim: %w", err)
	}
	resolvedSelf, err := filepath.EvalSymlinks(self)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(upstream) || resolvedUpstream == resolvedSelf {
		return fmt.Errorf("invalid upstream shim %q", upstream)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	proxy := false
	if len(args) > 0 && args[len(args)-1] == "start" {
		dir, err := os.Open(cwd)
		if err != nil {
			return err
		}
		spec, readErr := shimproxy.ReadBundleSpec(dir)
		_ = dir.Close()
		if readErr != nil {
			return fmt.Errorf("read shim bundle: %w", readErr)
		}
		proxy = spec.Annotations["sysrunc.io/fs"] == "true"
	}
	if !proxy {
		return syscall.Exec(upstream, append([]string{upstream}, args...), os.Environ())
	}
	if _, err := shimproxy.ValidateStart(args, cwd); err != nil {
		return err
	}
	options, err := io.ReadAll(io.LimitReader(os.Stdin, shimproxy.MaxOptions+1))
	if err != nil {
		return err
	}
	if len(options) > shimproxy.MaxOptions {
		return fmt.Errorf("shim options exceed proxy limit")
	}
	conn, err := net.DialUnix("unixpacket", nil, &net.UnixAddr{Name: shimproxy.SocketPath, Net: "unixpacket"})
	if err != nil {
		return fmt.Errorf("connect to outer FS shim proxy: %w", err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(shimproxy.Deadline()); err != nil {
		return err
	}
	dir, err := os.Open(cwd)
	if err != nil {
		return err
	}
	defer dir.Close()
	req := shimproxy.Request{Version: shimproxy.Version, Args: args, Cwd: cwd, Options: options, Env: map[string]string{}}
	for _, key := range []string{"TTRPC_ADDRESS", "GRPC_ADDRESS", "NAMESPACE", "MAX_SHIM_VERSION", "SCHED_CORE"} {
		if value, ok := os.LookupEnv(key); ok {
			req.Env[key] = value
		}
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if len(payload) > shimproxy.MaxPacket {
		return fmt.Errorf("shim start request exceeds proxy limit")
	}
	if _, _, err := conn.WriteMsgUnix(payload, unix.UnixRights(int(dir.Fd())), nil); err != nil {
		return err
	}
	buffer := make([]byte, shimproxy.MaxPacket)
	n, _, flags, _, err := conn.ReadMsgUnix(buffer, nil)
	if err != nil {
		return err
	}
	if flags&unix.MSG_TRUNC != 0 {
		return fmt.Errorf("truncated outer FS shim response")
	}
	var response shimproxy.Response
	if err := json.Unmarshal(buffer[:n], &response); err != nil {
		return err
	}
	_, _ = os.Stdout.Write(response.Stdout)
	_, _ = os.Stderr.Write(response.Stderr)
	if response.Error != "" || response.ExitCode != 0 {
		return fmt.Errorf("outer FS shim start failed: %s (exit %d)", response.Error, response.ExitCode)
	}
	return nil
}

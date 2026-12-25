package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/w7panel/sysrunc/fs/internal/runtimeconfig"
)

const originalClassAnnotation = "sysrunc.io/original-runtimeclass"
const upstreamHandlerAnnotation = "sysrunc.io/upstream-handler"

type containerRoute struct {
	Root     string `json:"root"`
	ID       string `json:"id"`
	Upstream string `json:"upstream"`
	Handler  string `json:"handler"`
}

type routeSelection struct {
	runtime string
	record  string
	created bool
	command string
	tracked bool
}

// 所有生命周期命令根据创建时的记录选择上游，不随节点路由更新漂移。
func selectContainerRoute(self string, args []string) (routeSelection, error) {
	var selected routeSelection
	data, err := os.ReadFile(self + ".routes")
	if os.IsNotExist(err) {
		selected.runtime, err = selectedRuntimePath(self)
		return selected, err
	}
	if err != nil {
		return selected, err
	}
	var table runtimeconfig.RouteState
	if err := json.Unmarshal(data, &table); err != nil {
		return selected, fmt.Errorf("read OCI routes: %w", err)
	}
	if table.Version != 2 {
		return selected, fmt.Errorf("unsupported OCI route version %d", table.Version)
	}
	root, command, id, err := routeCommand(args)
	if err != nil {
		return selected, err
	}
	selected.command = command
	if command == "list" {
		return selected, fmt.Errorf("dispatcher list is unsupported; query the upstream OCI runtime directly")
	}
	var defaultRuntime string
	for _, route := range table.Routes {
		if route.Handler == table.DefaultHandler {
			defaultRuntime = route.Upstream
		}
	}
	if defaultRuntime == "" {
		return selected, fmt.Errorf("default OCI route missing")
	}
	selected.runtime = defaultRuntime
	if id == "" {
		return selected, validateDelegate(self, selected.runtime)
	}
	selected.tracked = true
	dir := os.Getenv("SYSRUNC_OCI_ROUTE_DIR")
	if dir == "" {
		dir = "/run/sysrunc/oci-routes"
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return selected, err
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return selected, err
	}
	if !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return selected, fmt.Errorf("OCI route directory must be a private directory")
	}
	sum := sha256.Sum256([]byte(root + "\x00" + id))
	selected.record = filepath.Join(dir, hex.EncodeToString(sum[:])+".json")
	create := command == "create" || command == "run" || command == "restore"
	if !create {
		data, err := os.ReadFile(selected.record)
		if err != nil {
			return selected, fmt.Errorf("read pinned OCI route for %s: %w", id, err)
		}
		var pinned containerRoute
		if err := json.Unmarshal(data, &pinned); err != nil {
			return selected, err
		}
		if pinned.Root != root || pinned.ID != id {
			return selected, fmt.Errorf("OCI route identity mismatch")
		}
		selected.runtime = pinned.Upstream
		return selected, validateDelegate(self, selected.runtime)
	}
	bundle, _, err := bundleFor(args)
	if err != nil {
		return selected, err
	}
	spec, err := readBundleSpec(bundle)
	if err != nil {
		return selected, err
	}
	handler := spec.Annotations[upstreamHandlerAnnotation]
	original, hasOriginal := spec.Annotations[originalClassAnnotation]
	_, hasHandler := spec.Annotations[upstreamHandlerAnnotation]
	if hasOriginal != hasHandler || (original == "" && handler != "") || (original != "" && handler == "") {
		return selected, fmt.Errorf("inconsistent OCI route annotations")
	}
	if handler == "" {
		handler = table.DefaultHandler
	}
	found := false
	for _, route := range table.Routes {
		if route.Handler == handler && route.Eligible {
			selected.runtime = route.Upstream
			found = true
			break
		}
	}
	if !found {
		return selected, fmt.Errorf("OCI handler %q is not an eligible delegate", handler)
	}
	if err := validateDelegate(self, selected.runtime); err != nil {
		return selected, err
	}
	payload, err := json.Marshal(containerRoute{Root: root, ID: id, Upstream: selected.runtime, Handler: handler})
	if err != nil {
		return selected, err
	}
	// 临时文件完整写入后，以硬链接排他发布，读者不会看到部分 JSON。
	tmp, err := os.CreateTemp(dir, ".route-")
	if err != nil {
		return selected, err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(payload); err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return selected, err
	}
	if closeErr != nil {
		return selected, closeErr
	}
	if err := os.Link(tmp.Name(), selected.record); err != nil {
		return selected, fmt.Errorf("pin OCI route: %w", err)
	}
	selected.created = true
	return selected, nil
}

func validateDelegate(self, path string) error {
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "\x00\r\n") {
		return fmt.Errorf("OCI delegate must be an absolute path")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	own, err := filepath.EvalSymlinks(self)
	if err != nil {
		return err
	}
	st, err := os.Stat(resolved)
	if err != nil {
		return err
	}
	if resolved == own || strings.Contains(filepath.Base(resolved), "sysrunc-oci-runtime") || !st.Mode().IsRegular() || st.Mode().Perm()&0111 == 0 {
		return fmt.Errorf("invalid OCI delegate %q", path)
	}
	return nil
}

func (s routeSelection) finish(err error, detached bool) {
	if s.record == "" {
		return
	}
	if (s.created && err != nil) || (s.command == "delete" && err == nil) || (s.command == "run" && !detached) {
		_ = os.Remove(s.record)
	}
}

// OCI global options precede the command; command operands may contain flag-like arguments.
func routeCommand(args []string) (root, command, id string, err error) {
	root = "/run/runc"
	at := -1
	commands := map[string]bool{"create": true, "run": true, "restore": true, "start": true, "exec": true, "state": true, "kill": true, "delete": true, "update": true, "pause": true, "resume": true, "events": true, "ps": true, "checkpoint": true, "list": true, "spec": true, "features": true}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--root" {
			if i+1 >= len(args) {
				return "", "", "", fmt.Errorf("--root requires a value")
			}
			i++
			root = args[i]
			continue
		}
		if strings.HasPrefix(a, "--root=") {
			root = strings.TrimPrefix(a, "--root=")
			continue
		}
		if a == "--log" || a == "--log-format" || a == "--criu" || a == "--rootless" {
			i++
			continue
		}
		if commands[a] {
			command = a
			at = i
			break
		}
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return
	}
	if at < 0 || command == "list" || command == "spec" || command == "features" {
		return
	}
	valueFlags := map[string]bool{"--bundle": true, "-b": true, "--console-socket": true, "--pid-file": true, "--process": true, "-p": true, "--user": true, "-u": true, "--cwd": true, "--env": true, "-e": true, "--cap": true, "--cgroup": true, "--preserve-fds": true, "--detach-keys": true, "--image-path": true, "--work-path": true, "--parent-path": true, "--resources": true, "-r": true, "--interval": true, "--timeout": true, "--lsm-profile": true, "--apparmor": true, "--process-label": true}
	for i := at + 1; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			if i+1 < len(args) {
				id = args[i+1]
			}
			break
		}
		if valueFlags[a] {
			i++
			continue
		}
		if strings.HasPrefix(a, "-") {
			continue
		}
		id = a
		break
	}
	if id == "" {
		err = fmt.Errorf("OCI %s requires a container ID", command)
	}
	return
}

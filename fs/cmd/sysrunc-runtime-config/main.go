// sysrunc-runtime-config 在节点视图中解析源运行时并生成独立 handler。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/w7panel/sysrunc/fs/internal/runtimeconfig"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "sysrunc-runtime-config:", err)
		os.Exit(1)
	}
}
func run() error {
	config := flag.String("config", "", "containerd config path; empty reads target process arguments")
	pid := flag.Int("pid", 0, "target containerd PID; zero requires one matching process")
	upstream := flag.String("upstream", "", "explicit upstream absolute path")
	wrapper := flag.String("wrapper", "/usr/bin/sysrunc-oci-runtime", "independent handler adapter")
	socket := flag.String("snapshotter-socket", "", "Sysrunc snapshotter socket; empty inherits source snapshotter")
	format := flag.String("format", "delegate", "delegate, handler, config, or path")
	template := flag.String("template", "", "K3s template to preserve; a missing file uses the base template")
	multi := flag.Bool("multi", false, "proxy default handler and discover compatible OCI delegates")
	stateFile := flag.String("state", "", "previous route state JSON")
	inner := flag.Bool("inner", false, "restrict OOM score adjustment for nested containerd; requires --format config")
	flag.Parse()
	if *inner && *format != "config" {
		return fmt.Errorf("--inner requires --format config")
	}
	selected, path, err := findContainerd(*pid, *config)
	if err != nil {
		return err
	}
	if *format == "path" {
		fmt.Println(path)
		return nil
	}
	data, err := dumpConfig(selected, path)
	if err != nil {
		return err
	}
	m, err := runtimeconfig.ParseEffective(data)
	if err != nil {
		return err
	}
	if *inner {
		if err := runtimeconfig.ConfigureInnerRuntime(m); err != nil {
			return err
		}
	}
	if *multi {
		return runMulti(m, selected, *upstream, *wrapper, *socket, *format, *template, *stateFile)
	}
	source, err := runtimeconfig.Source(m)
	if err != nil {
		return err
	}
	env, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", selected))
	if err != nil {
		return err
	}
	runtimePATH := ""
	for _, e := range strings.Split(string(env), "\x00") {
		if strings.HasPrefix(e, "PATH=") {
			runtimePATH = strings.TrimPrefix(e, "PATH=")
		}
	}
	resolved, origin, err := runtimeconfig.Resolve(source, *upstream, runtimePATH)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "runtime source=%s path=%s containerdPID=%d config=%s\n", origin, resolved, selected, path)
	if *format == "delegate" {
		fmt.Println(resolved)
		return nil
	}
	if *format != "handler" && *format != "config" {
		return fmt.Errorf("unknown output format %q", *format)
	}
	if !filepath.IsAbs(*wrapper) {
		return fmt.Errorf("wrapper must be absolute")
	}
	data, err = runtimeconfig.Generate(m, *wrapper, *socket, *format == "handler")
	if err != nil {
		return err
	}
	if *template != "" {
		original, readErr := os.ReadFile(*template)
		if readErr != nil && !os.IsNotExist(readErr) {
			return readErr
		}
		data = []byte(runtimeconfig.Template(string(original), data))
	}
	_, err = os.Stdout.Write(data)
	return err
}

func runMulti(m map[string]any, selected int, upstream, wrapper, socket, format, template, stateFile string) error {
	if !filepath.IsAbs(wrapper) {
		return fmt.Errorf("wrapper must be absolute")
	}
	if format == "handler" && template != "" {
		return fmt.Errorf("K3s handler proxy requires a full effective config; use --format config")
	}
	var previous runtimeconfig.RouteState
	if stateFile != "" {
		data, err := os.ReadFile(stateFile)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if len(data) > 0 {
			if err := json.Unmarshal(data, &previous); err != nil {
				return fmt.Errorf("read route state: %w", err)
			}
		}
	}
	if format == "restore" || format == "restore-template" {
		if len(previous.Routes) == 0 {
			return fmt.Errorf("route state is required to restore handlers")
		}
		var data []byte
		var err error
		if format == "restore-template" {
			original, readErr := os.ReadFile(template)
			if readErr != nil {
				return readErr
			}
			var result string
			result, err = runtimeconfig.RemoveRouteTemplate(string(original))
			data = []byte(result)
		} else {
			data, err = runtimeconfig.RestoreRoutes(m, previous)
		}
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(data)
		return err
	}
	env, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", selected))
	if err != nil {
		return err
	}
	runtimePATH := ""
	for _, entry := range strings.Split(string(env), "\x00") {
		if strings.HasPrefix(entry, "PATH=") {
			runtimePATH = strings.TrimPrefix(entry, "PATH=")
		}
	}
	state := previous
	// The installer passes the freshly planned routes back for rendering.
	// Replanning against the still-running containerd config would interpret
	// an old wrapper as drift whenever the delegate or release path changes.
	if (format != "config" && format != "handler" && format != "wrappers") || len(state.Routes) == 0 {
		state, err = runtimeconfig.PlanRoutes(m, previous, wrapper, upstream, runtimePATH)
		if err != nil {
			return err
		}
	}
	if format == "routes" {
		return json.NewEncoder(os.Stdout).Encode(state)
	}
	if format == "wrappers" {
		for _, route := range state.Routes {
			if route.Wrapper == "" {
				continue
			}
			if strings.ContainsAny(route.Wrapper+route.Upstream, "\t\n") {
				return fmt.Errorf("runtime path contains a tab or newline")
			}
			fmt.Printf("%s\t%s\n", route.Wrapper, route.Upstream)
		}
		return nil
	}
	if format == "delegate" {
		for _, route := range state.Routes {
			if route.Handler == state.DefaultHandler {
				fmt.Println(route.Upstream)
				return nil
			}
		}
	}
	if format != "config" && format != "handler" {
		return fmt.Errorf("unknown multi output format %q", format)
	}
	var data []byte
	if format == "config" {
		data, err = runtimeconfig.ApplyRoutes(m, state, socket)
	} else {
		data, err = runtimeconfig.RouteFragment(m, state, socket)
	}
	if err != nil {
		return err
	}
	if template != "" {
		original, readErr := os.ReadFile(template)
		if readErr != nil && !os.IsNotExist(readErr) {
			return readErr
		}
		result, err := runtimeconfig.TemplateRoutes(string(original), data, state)
		if err != nil {
			return err
		}
		data = []byte(result)
	}
	_, err = os.Stdout.Write(data)
	return err
}
func findContainerd(requested int, config string) (int, string, error) {
	return findContainerdIn("/proc", requested, config)
}

func findContainerdIn(procRoot string, requested int, config string) (int, string, error) {
	dirs, err := filepath.Glob(filepath.Join(procRoot, "[0-9]*"))
	if err != nil {
		return 0, "", err
	}
	selfRoot, err := os.Stat(filepath.Join(procRoot, "self/root"))
	if err != nil {
		return 0, "", err
	}
	found := 0
	selectedPath := ""
	for _, dir := range dirs {
		pid, _ := strconv.Atoi(filepath.Base(dir))
		if requested != 0 && pid != requested {
			continue
		}
		// hostPID 可见内层 containerd；只选择与调用者同一节点根目录的进程。
		nodeRoot, rootErr := os.Stat(dir + "/root")
		if rootErr != nil || !os.SameFile(selfRoot, nodeRoot) {
			continue
		}
		exe, err := os.Readlink(dir + "/exe")
		if err != nil {
			continue
		}
		executable := filepath.Base(strings.TrimSuffix(exe, " (deleted)"))
		comm, _ := os.ReadFile(dir + "/comm")
		embeddedK3s := executable == "k3s" && strings.TrimSpace(string(comm)) == "containerd"
		if executable != "containerd" && !embeddedK3s {
			continue
		}
		raw, err := os.ReadFile(dir + "/cmdline")
		if err != nil {
			return 0, "", err
		}
		args := strings.Split(string(raw), "\x00")
		p := "/etc/containerd/config.toml"
		// K3s 内置 containerd 重写了 argv；必须由调用方明确提供节点配置文件。
		if embeddedK3s {
			if config == "" {
				return 0, "", fmt.Errorf("embedded K3s containerd requires --config")
			}
			p = config
		}
		for i, a := range args {
			if (a == "--config" || a == "-c") && i+1 < len(args) {
				p = args[i+1]
			}
			if strings.HasPrefix(a, "--config=") {
				p = strings.TrimPrefix(a, "--config=")
			}
			if strings.HasPrefix(a, "-c=") {
				p = strings.TrimPrefix(a, "-c=")
			}
		}
		if !filepath.IsAbs(p) {
			return 0, "", fmt.Errorf("containerd config path must be absolute")
		}
		if config != "" && filepath.Clean(config) != filepath.Clean(p) {
			continue
		}
		if found != 0 {
			return 0, "", fmt.Errorf("multiple containerd processes; specify --pid or --config")
		}
		found = pid
		selectedPath = p
	}
	if found == 0 {
		return 0, "", fmt.Errorf("target containerd process not found")
	}
	return found, selectedPath, nil
}

// 使用目标进程的同一可执行文件，避免模拟不同 containerd 版本的 imports 语义。
func dumpConfig(pid int, path string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, fmt.Sprintf("/proc/%d/exe", pid), "--config", path, "config", "dump")
	// K3s 根据 argv[0] 选择内置 containerd 命令。
	cmd.Args[0] = "containerd"
	data, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("target containerd config dump failed: %w", err)
	}
	return data, nil
}

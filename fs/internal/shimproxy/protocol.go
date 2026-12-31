package shimproxy

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	specs "github.com/opencontainers/runtime-spec/specs-go"
	"golang.org/x/sys/unix"
)

const (
	Annotation = "sysrunc.io/inner-shim-proxy"
	SocketDir  = "/run/sysrunc/shim-proxy"
	SocketPath = SocketDir + "/proxy.sock"
	Version    = 1
	MaxPacket  = 64 << 10
	MaxOptions = 24 << 10
)

func Deadline() time.Time { return time.Now().Add(60 * time.Second) }

type Request struct {
	Version int               `json:"version"`
	Args    []string          `json:"args"`
	Cwd     string            `json:"cwd"`
	Env     map[string]string `json:"env"`
	Options []byte            `json:"options,omitempty"`
}

type Response struct {
	ExitCode int    `json:"exit_code"`
	Stdout   []byte `json:"stdout,omitempty"`
	Stderr   []byte `json:"stderr,omitempty"`
	Error    string `json:"error,omitempty"`
}

// ValidateStart accepts only the shim bootstrap command. Other shim actions
// retain the inner runtime's ordinary lifecycle path.
func ValidateStart(args []string, cwd string) (string, error) {
	if len(args) < 2 || args[len(args)-1] != "start" {
		return "", fmt.Errorf("only shim start may be proxied")
	}
	id, namespace := "", ""
	for i := 0; i < len(args)-1; i++ {
		switch args[i] {
		case "-id", "-namespace", "-address", "-publish-binary":
			if i+1 >= len(args)-1 || args[i+1] == "" {
				return "", fmt.Errorf("missing shim option value for %s", args[i])
			}
			if args[i] == "-id" {
				id = args[i+1]
			}
			if args[i] == "-namespace" {
				namespace = args[i+1]
			}
			i++
		case "-debug":
		default:
			return "", fmt.Errorf("unsupported shim option %q", args[i])
		}
	}
	if namespace != "k8s.io" || len(id) != 64 || strings.Trim(id, "0123456789abcdef") != "" {
		return "", fmt.Errorf("invalid inner shim identity")
	}
	const prefix = "/run/k3s/containerd/io.containerd.runtime.v2.task/k8s.io/"
	if !filepath.IsAbs(cwd) || filepath.Clean(cwd) != cwd || cwd != prefix+id {
		return "", fmt.Errorf("shim bundle is outside the inner K3s task root")
	}
	return id, nil
}

func ReadBundleSpec(dir *os.File) (*specs.Spec, error) {
	fd, err := unix.Openat(int(dir.Fd()), "config.json", unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), "config.json")
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 1<<20))
	if err != nil {
		return nil, err
	}
	var spec specs.Spec
	if err := json.Unmarshal(data, &spec); err != nil {
		return nil, err
	}
	return &spec, nil
}

// sysrunc-oci-prep prepares an OCI bundle before an unmodified runtime reads it.
// A CRI shim or runtime wrapper can call it before invoking runc or crun.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	specs "github.com/opencontainers/runtime-spec/specs-go"
	"github.com/w7panel/sysrunc/fs/internal/oci"
	"github.com/w7panel/sysrunc/fs/internal/shimproxy"
	pb "github.com/w7panel/sysrunc/pkg/ipc/api/fs/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

func main() {
	bundle := flag.String("bundle", "", "OCI bundle directory")
	hook := flag.String("hook", "", "absolute path to sysrunc-oci-hook")
	poststartMount := flag.Bool("poststart-mount", true, "install the fallback OCI poststart mount hook")
	checkFS := flag.Bool("check-fs", false, "check that sysrunc-fs serves its state channel")
	flag.Parse()
	if *checkFS {
		if err := checkFSService("/run/sysrunc/sysfs.sock"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := prepareWithMountMode(*bundle, *hook, *poststartMount); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// Mount rejects this empty request before touching any container.
// InvalidArgument proves the state service is registered; an empty gRPC server
// also accepts connections, but responds with Unimplemented instead.
func checkFSService(socket string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := grpc.DialContext(ctx, "unix://"+socket,
		grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithBlock())
	if err != nil {
		return fmt.Errorf("connect to sysrunc-fs state channel: %w", err)
	}
	defer conn.Close()
	_, err = pb.NewSysruncLifecycleV1Client(conn).Mount(ctx, &pb.MountRequest{})
	if status.Code(err) != codes.InvalidArgument {
		return fmt.Errorf("sysrunc-fs state channel unavailable: %v", err)
	}
	return nil
}

func prepare(bundle, hook string) error {
	return prepareWithFuse(bundle, hook, "/dev/fuse")
}

func prepareWithFuse(bundle, hook, fuseSource string) error {
	return prepareWithFuseAndMountMode(bundle, hook, fuseSource, true)
}

func prepareWithMountMode(bundle, hook string, poststartMount bool) error {
	return prepareWithFuseAndMountMode(bundle, hook, "/dev/fuse", poststartMount)
}

func prepareWithFuseAndMountMode(bundle, hook, fuseSource string, poststartMount bool) error {
	if !filepath.IsAbs(bundle) || !filepath.IsAbs(hook) {
		return fmt.Errorf("bundle and hook paths must be absolute")
	}
	path := filepath.Join(bundle, "config.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var spec specs.Spec
	if err := json.Unmarshal(data, &spec); err != nil {
		return fmt.Errorf("decode OCI spec: %w", err)
	}
	scenario := spec.Annotations["sysrunc.io/seccomp-scenario"]
	if scenario != "" {
		if scenario != "normal" && scenario != "sysinfo-only" {
			return fmt.Errorf("sysrunc.io/seccomp-scenario=%q is unsupported", scenario)
		}
		if spec.Annotations[oci.FSAnnotation] != "true" {
			return fmt.Errorf("sysrunc.io/seccomp-scenario requires %s=true", oci.FSAnnotation)
		}
	}
	viewOnly := false
	if spec.Annotations[oci.FSAnnotation] == "true" {
		rootfsOnly, err := rootfsOnlyRuntime()
		if err != nil {
			return err
		}
		if rootfsOnly {
			return fmt.Errorf("inner Sysrunc supports rootfs only; %s=true is unsupported", oci.FSAnnotation)
		}
		executable, err := os.Executable()
		if err != nil {
			return err
		}
		viewOnly, err = viewOnlyRelease(executable)
		if err != nil {
			return err
		}
	}
	// 内部模式只由安装目录决定，不信任 Pod 输入。
	delete(spec.Annotations, oci.ViewOnlyAnnotation)
	if viewOnly {
		if scenario == "sysinfo-only" {
			return fmt.Errorf("sysrunc.io/seccomp-scenario=%q is unavailable in view-only FS", scenario)
		}
		spec.Annotations[oci.ViewOnlyAnnotation] = "true"
		if err := validateViewOnlyProfile(&spec); err != nil {
			return err
		}
	}
	if spec.Annotations[shimproxy.Annotation] != "" {
		if spec.Annotations[shimproxy.Annotation] != "true" || viewOnly || spec.Annotations[oci.FSAnnotation] != "true" {
			return fmt.Errorf("%s requires host FS mode and %s=true", shimproxy.Annotation, oci.FSAnnotation)
		}
		if spec.Annotations["io.kubernetes.cri.container-name"] == "k3s-server" {
			userNS := false
			if spec.Linux != nil {
				for _, ns := range spec.Linux.Namespaces {
					userNS = userNS || ns.Type == specs.UserNamespace
				}
			}
			if !userNS {
				return fmt.Errorf("%s requires an outer user namespace", shimproxy.Annotation)
			}
			if err := addShimProxyDirectory(&spec, shimproxy.SocketDir); err != nil {
				return err
			}
		}
	}
	if err := oci.ValidateSystemContainer(&spec); err != nil {
		return err
	}
	// Regenerate internal mount handoffs from rootfs intent, never Pod input.
	_, discardedHandoff := spec.Annotations["sysrunc.io/persistent-special"]
	delete(spec.Annotations, "sysrunc.io/persistent-special")
	varRunRewritten := rewriteVarRunMounts(&spec, bundle) || discardedHandoff
	fsEnabled := oci.Enabled(&spec)
	rootfsEnabled := oci.RootfsEnabled(&spec)
	nestedSysfs, err := oci.PrepareNestedSysfs(&spec)
	if err != nil {
		return err
	}
	systemdCgroup := oci.PrepareSystemdCgroup(&spec)
	if !fsEnabled && !rootfsEnabled && !oci.SystemContainerEnabled(&spec) && !nestedSysfs && !systemdCgroup {
		if varRunRewritten || viewOnly {
			return writeSpec(bundle, path, &spec)
		}
		return nil
	}
	if rootfsEnabled && !fsEnabled {
		if err := oci.PrepareRootfsDevice(&spec, fuseSource); err != nil {
			return err
		}
	}
	if rootfsEnabled || oci.SystemContainerEnabled(&spec) {
		if err := oci.PrepareLiteSpec(&spec, bundle); err != nil {
			return err
		}
	}
	if systemdCgroup {
		if err := oci.PrepareSystemdSecurity(&spec, bundle); err != nil {
			return err
		}
	}
	needsMountHook := fsEnabled || oci.SpecialMounts(&spec) != ""
	needsHook := needsMountHook || systemdCgroup
	if !needsHook {
		return writeSpec(bundle, path, &spec)
	}
	if spec.Hooks == nil {
		spec.Hooks = &specs.Hooks{}
	}
	installed := false
	for _, existing := range spec.Hooks.Prestart {
		if existing.Path == hook {
			if fsEnabled && !viewOnly {
				if spec.Linux == nil || spec.Linux.Seccomp == nil || spec.Linux.Seccomp.ListenerPath != oci.ListenerPath {
					return fmt.Errorf("OCI hook already installed without FS listener")
				}
			} else if spec.Linux != nil && spec.Linux.Seccomp != nil && spec.Linux.Seccomp.ListenerPath == oci.ListenerPath {
				return fmt.Errorf("rootfs-only OCI hook has an FS listener")
			}
			installed = true
			break
		}
	}
	if !installed {
		if fsEnabled && !viewOnly {
			if err := oci.AddSeccompTrapsForScenario(&spec, scenario); err != nil {
				return err
			}
		}
		spec.Hooks.Prestart = append(spec.Hooks.Prestart, specs.Hook{Path: hook, Args: []string{hook}})
	}
	mountInstalled := false
	for _, existing := range spec.Hooks.Poststart {
		if existing.Path == hook && len(existing.Args) == 2 && existing.Args[1] == "--mount" {
			mountInstalled = true
			break
		}
	}
	if !mountInstalled && poststartMount && needsMountHook {
		spec.Hooks.Poststart = append(spec.Hooks.Poststart, specs.Hook{Path: hook, Args: []string{hook, "--mount"}})
	}
	if mountInstalled && !poststartMount {
		return fmt.Errorf("bundle already has a poststart FS mount hook")
	}
	if fsEnabled {
		oci.AllowFuseDevice(&spec)
	}
	return writeSpec(bundle, path, &spec)
}

func addShimProxyDirectory(spec *specs.Spec, dir string) error {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("host shim proxy directory unavailable: %v", err)
	}
	socket, err := os.Lstat(filepath.Join(dir, "proxy.sock"))
	if err != nil || socket.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("host shim proxy socket unavailable: %v", err)
	}
	for _, mount := range spec.Mounts {
		if filepath.Clean(mount.Destination) == shimproxy.SocketDir {
			return fmt.Errorf("duplicate host shim proxy directory mount")
		}
	}
	spec.Mounts = append(spec.Mounts, specs.Mount{
		Destination: shimproxy.SocketDir, Source: dir,
		Type: "bind", Options: []string{"rbind", "ro", "nosuid", "nodev", "noexec"},
	})
	return nil
}

func viewOnlyRelease(executable string) (bool, error) {
	marker := filepath.Join(filepath.Dir(executable), "sysrunc-oci-prep.view-only")
	info, err := os.Lstat(marker)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("invalid view-only marker %s", marker)
	}
	return true, nil
}

func validateViewOnlyProfile(spec *specs.Spec) error {
	if spec.Linux == nil || spec.Linux.Seccomp == nil {
		return nil
	}
	profile := spec.Linux.Seccomp
	if profile.ListenerPath != "" || profile.DefaultAction == specs.ActNotify {
		return fmt.Errorf("view-only FS cannot install a seccomp notification listener")
	}
	for _, rule := range profile.Syscalls {
		if rule.Action == specs.ActNotify {
			return fmt.Errorf("view-only FS cannot install seccomp notifications")
		}
	}
	return nil
}

func rootfsOnlyRuntime() (bool, error) {
	if os.Getenv("SYSRUNC_ROOTFS_ONLY") == "true" {
		return true, nil
	}
	executable, err := os.Executable()
	if err != nil {
		return false, fmt.Errorf("locate OCI prep executable: %w", err)
	}
	return rootfsOnlyRelease(executable)
}

func rootfsOnlyRelease(executable string) (bool, error) {
	marker := filepath.Join(filepath.Dir(executable), "sysrunc-oci-prep.rootfs-only")
	info, err := os.Lstat(marker)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("inspect rootfs-only marker: %w", err)
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("invalid rootfs-only marker %s", marker)
	}
	return true, nil
}

// Some fuse-overlayfs versions return EAGAIN from openat2(RESOLVE_IN_ROOT)
// when runc resolves a mountpoint through the usual /var/run -> /run link.
// The target remains visible at /var/run, but runc can create it through the
// real directory instead. Rewrite only when the image has that exact link.
func rewriteVarRunMounts(spec *specs.Spec, bundle string) bool {
	if spec.Root == nil || spec.Root.Path == "" {
		return false
	}
	root := spec.Root.Path
	if !filepath.IsAbs(root) {
		root = filepath.Join(bundle, root)
	}
	link, err := os.Readlink(filepath.Join(root, "var/run"))
	if err != nil || (link != "../run" && link != "/run") {
		return false
	}
	run, err := os.Lstat(filepath.Join(root, "run"))
	if err != nil || !run.IsDir() {
		return false
	}
	changed := false
	for i := range spec.Mounts {
		if strings.HasPrefix(spec.Mounts[i].Destination, "/var/run/") {
			spec.Mounts[i].Destination = "/run/" + strings.TrimPrefix(spec.Mounts[i].Destination, "/var/run/")
			changed = true
		}
	}
	return changed
}

func writeSpec(bundle, path string, spec *specs.Spec) error {
	encoded, err := json.MarshalIndent(spec, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	tmp, err := os.CreateTemp(bundle, ".sysrunc-config-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(encoded); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

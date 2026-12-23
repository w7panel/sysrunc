//go:build linux

package sysruncsnapshotter

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/containerd/containerd/v2/core/mount"
	"github.com/containerd/containerd/v2/core/snapshots"
	"github.com/containerd/containerd/v2/core/snapshots/storage"
	"github.com/w7panel/sysrunc/snapshotter/rootfs"
	"golang.org/x/sys/unix"
)

func TestOverlaySelection(t *testing.T) {
	for _, tc := range []struct {
		name string
		spec rootfs.RootfsRwLayerSpec
		err  error
		want string
	}{
		{name: "unconfigured", err: rootfs.ErrRootfsRwLayerNotConfigured, want: "overlay"},
		{name: "sidecar", spec: rootfs.RootfsRwLayerSpec{Sidecar: true}, want: "overlay"},
		{name: "invalid", err: errors.New("invalid rootfs annotation")},
		{name: "missing-sidecar", err: rootfs.ErrSidecarSpecUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := &snapshotter{root: t.TempDir(), rootfsHooks: RootfsHooks{
				IdentityResolver: fakeIdentityResolver{}, MetadataResolver: fakeMetadataResolver{spec: tc.spec, err: tc.err},
				PVCResolver: fakePVCResolver{}, Preparer: fakePreparer{},
			}}
			ms, err := o.mounts(context.Background(), "app", storage.Snapshot{Kind: snapshots.KindActive, ID: "2", ParentIDs: []string{"1"}}, snapshots.Info{})
			if tc.want == "" {
				if err == nil {
					t.Fatal("invalid persistence must not fall back to local overlay")
				}
				return
			}
			if err != nil || len(ms) != 1 || ms[0].Type != tc.want {
				t.Fatalf("mounts=%+v err=%v", ms, err)
			}
		})
	}
}

// 在独立 mount namespace 中运行；同时覆盖真实读写、whiteout 和原生 ID 映射。
func TestKernelOverlayIntegration(t *testing.T) {
	if os.Getenv("SYSRUNC_OVERLAY_INTEGRATION") != "1" {
		t.Skip("requires private mount namespace and mount privileges")
	}
	for _, mapped := range []bool{false, true} {
		name := "plain"
		if mapped {
			name = "userns"
		}
		t.Run(name, func(t *testing.T) {
			if mapped && runningInNestedUserNS() {
				t.Skip("nested test covers unmapped inner containers")
			}
			ctx := context.Background()
			sn, err := NewSnapshotter(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer sn.Close()
			base, err := sn.Prepare(ctx, "base", "")
			if err != nil {
				t.Fatal(err)
			}
			for _, file := range []string{"image-file", "deleted"} {
				if err := os.WriteFile(filepath.Join(base[0].Source, file), []byte("from-image"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if err := sn.Commit(ctx, "image", "base"); err != nil {
				t.Fatal(err)
			}
			labels := map[string]string{}
			if mapped {
				labels[snapshots.LabelSnapshotUIDMapping] = "0:100000:65536"
				labels[snapshots.LabelSnapshotGIDMapping] = "0:100000:65536"
			}
			ms, err := sn.Prepare(ctx, "app", "image", snapshots.WithLabels(labels))
			if err != nil {
				t.Fatal(err)
			}
			if len(ms) != 1 || ms[0].Type != "overlay" {
				t.Fatalf("not kernel overlay: %+v", ms)
			}
			for _, opt := range ms[0].Options {
				if strings.Contains(opt, "uidmapping") {
					t.Fatal("FUSE mapping on native overlay")
				}
			}
			target := t.TempDir()
			if err := mount.All(ms, target); err != nil {
				t.Fatal(err)
			}
			mounted := true
			defer func() {
				if mounted {
					mount.UnmountAll(target, 0)
				}
			}()
			var stat unix.Statfs_t
			if err := unix.Statfs(target, &stat); err != nil || stat.Type != unix.OVERLAYFS_SUPER_MAGIC {
				t.Fatalf("statfs=%+v err=%v", stat, err)
			}
			if mapped {
				for _, p := range []string{target, filepath.Join(target, "image-file")} {
					st, err := os.Stat(p)
					if err != nil {
						t.Fatal(err)
					}
					id := st.Sys().(*syscall.Stat_t)
					if id.Uid != 100000 || id.Gid != 100000 {
						t.Fatalf("wrong ownership %s: %d:%d", p, id.Uid, id.Gid)
					}
				}
			}
			if err := os.WriteFile(filepath.Join(target, "marker"), []byte("overlay-write"), 0644); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(target, "deleted")); err != nil {
				t.Fatal(err)
			}
			if err := mount.UnmountAll(target, 0); err != nil {
				t.Fatal(err)
			}
			mounted = false
			ms, err = sn.Mounts(ctx, "app")
			if err != nil {
				t.Fatal(err)
			}
			if err := mount.All(ms, target); err != nil {
				t.Fatal(err)
			}
			mounted = true
			if data, err := os.ReadFile(filepath.Join(target, "marker")); err != nil || string(data) != "overlay-write" {
				t.Fatalf("marker %q: %v", data, err)
			}
			if _, err := os.Stat(filepath.Join(target, "deleted")); !os.IsNotExist(err) {
				t.Fatalf("whiteout lost: %v", err)
			}
			if mapped {
				if err := mount.UnmountAll(target, 0); err != nil {
					t.Fatal(err)
				}
				mounted = false
				ms, err = sn.Mounts(ctx, "app")
				if err != nil {
					t.Fatal(err)
				}
				// 与 CRI 镜像 VOLUME 初始化相同：只读挂载并移除 ID 映射。
				ms[0].Options = append(ms[0].Options, "ro")
				ms = mount.RemoveIDMapOption(ms)
				if err := mount.All(ms, target); err != nil {
					t.Fatalf("CRI volume source mount: %v", err)
				}
				mounted = true
				st, err := os.Stat(filepath.Join(target, "image-file"))
				if err != nil {
					t.Fatal(err)
				}
				id := st.Sys().(*syscall.Stat_t)
				if id.Uid != 0 || id.Gid != 0 {
					t.Fatalf("CRI volume source must be unshifted: %d:%d", id.Uid, id.Gid)
				}
			}
			t.Logf("kernel overlay read/write/remount/whiteout passed, mapped=%v", mapped)
		})
	}
}

func TestPersistentOverlayIntegration(t *testing.T) {
	if os.Getenv("SYSRUNC_OVERLAY_INTEGRATION") != "1" {
		t.Skip("requires private mount namespace and mount privileges")
	}
	ctx := context.Background()
	pvc := t.TempDir()
	hooks := RootfsHooks{
		IdentityResolver: fakeIdentityResolver{request: rootfs.RootfsRwLayerRequest{SnapshotKey: "app", ContainerName: "app"}},
		MetadataResolver: fakeMetadataResolver{spec: rootfs.RootfsRwLayerSpec{VolumeName: "rootfs", Path: "app"}},
		PVCResolver:      fakePVCResolver{path: pvc}, Preparer: rootfs.NewLocalPreparer(),
	}
	sn, err := NewSnapshotter(t.TempDir(), WithRootfsHooks(hooks))
	if err != nil {
		t.Fatal(err)
	}
	defer sn.Close()
	base, err := sn.Prepare(ctx, "base", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base[0].Source, "image-file"), []byte("image"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := sn.Commit(ctx, "image", "base"); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	for _, key := range []string{"app-first", "app-second"} {
		ms, err := sn.Prepare(ctx, key, "image")
		if err != nil {
			t.Fatal(err)
		}
		want := "fuse3.fuse-overlayfs"
		if runningInNestedUserNS() {
			want = "bind"
		}
		if len(ms) != 1 || ms[0].Type != want {
			t.Fatalf("persistent rootfs type: %+v", ms)
		}
		if err := mount.All(ms, target); err != nil {
			t.Fatal(err)
		}
		func() {
			defer mount.UnmountAll(target, 0)
			if key == "app-first" {
				if _, err := os.Stat(filepath.Join(target, "image-file")); err != nil {
					t.Fatal(err)
				}
			} else if _, err := os.Stat(filepath.Join(target, "image-file")); !os.IsNotExist(err) {
				t.Fatalf("persistent whiteout lost: %v", err)
			}
			marker := filepath.Join(target, "marker")
			if key == "app-first" {
				if err := os.WriteFile(marker, []byte("persistent"), 0644); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(filepath.Join(target, "image-file")); err != nil {
					t.Fatal(err)
				}
			} else {
				if data, err := os.ReadFile(marker); err != nil || string(data) != "persistent" {
					t.Fatalf("marker lost: %q %v", data, err)
				}
			}
		}()
		if err := sn.Remove(ctx, key); err != nil {
			t.Fatal(err)
		}
		// 删除当前快照后 PVC 的 upper 必须保留。
		if _, err := os.Stat(filepath.Join(pvc, "app", "upper", "marker")); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMappedRootID(t *testing.T) {
	for _, tc := range []struct {
		mapping string
		want    int
		invalid bool
	}{
		{"", 0, false}, {"0:100000:65536", 100000, false}, {"1:200000:10,0:100000:1", 100000, false},
		{"1:100000:65536", 0, true}, {"0:100000:0", 0, true}, {"0:-1:1", 0, true},
		{"0:4294967295:1", 0, true}, {"0:10:1,0:20:1", 0, true}, {"0:1:1:2", 0, true},
	} {
		got, err := mappedRootID(tc.mapping)
		if tc.invalid {
			if err == nil {
				t.Fatalf("accepted %q", tc.mapping)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Fatalf("mapping %q: got %d, %v", tc.mapping, got, err)
		}
	}
}

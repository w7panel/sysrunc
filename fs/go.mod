module github.com/w7panel/sysrunc/fs

go 1.25.0

require (
	bazil.org/fuse v0.0.0-00010101000000-000000000000
	github.com/cilium/ebpf v0.17.3
	github.com/coreos/go-systemd v0.0.0-20191104093116-d3cd4ed1dbcf
	github.com/godbus/dbus/v5 v5.1.0
	github.com/hashicorp/go-immutable-radix v1.3.0
	github.com/moby/sys/mountinfo v0.7.2
	github.com/opencontainers/cgroups v0.0.4
	github.com/opencontainers/runc v1.3.7
	github.com/opencontainers/runtime-spec v1.2.1
	github.com/pelletier/go-toml/v2 v2.2.3
	github.com/pkg/profile v1.5.0
	github.com/seccomp/libseccomp-golang v0.10.0
	github.com/sirupsen/logrus v1.9.4
	github.com/spf13/afero v1.4.1
	github.com/stretchr/testify v1.11.1
	github.com/urfave/cli v1.22.16
	github.com/vishvananda/netlink v1.3.0
	github.com/w7panel/sysrunc/pkg/capability v0.0.0-00010101000000-000000000000
	github.com/w7panel/sysrunc/pkg/formatter v0.0.0-20210709231355-1ea69f2f6dbb
	github.com/w7panel/sysrunc/pkg/fsPolicy v0.0.0
	github.com/w7panel/sysrunc/pkg/ipc v0.0.0-00010101000000-000000000000
	github.com/w7panel/sysrunc/pkg/linuxUtils v0.0.0-00010101000000-000000000000
	github.com/w7panel/sysrunc/pkg/pidfd v0.0.0-00010101000000-000000000000
	github.com/w7panel/sysrunc/pkg/utils v0.0.0-00010101000000-000000000000
	golang.org/x/sync v0.20.0
	golang.org/x/sys v0.45.0
	google.golang.org/grpc v1.82.1
	google.golang.org/protobuf v1.36.11
	gopkg.in/hlandau/service.v1 v1.0.7
)

require (
	cyphar.com/go-pathrs v0.2.1 // indirect
	github.com/checkpoint-restore/go-criu/v6 v6.3.0 // indirect
	github.com/containerd/console v1.0.5 // indirect
	github.com/coreos/go-systemd/v22 v22.5.0 // indirect
	github.com/cpuguy83/go-md2man/v2 v2.0.5 // indirect
	github.com/cyphar/filepath-securejoin v0.6.0 // indirect
	github.com/davecgh/go-spew v1.1.1 // indirect
	github.com/hashicorp/go-uuid v1.0.1 // indirect
	github.com/hashicorp/golang-lru v0.5.1 // indirect
	github.com/moby/moby/client v0.5.0 // indirect
	github.com/moby/sys/capability v0.4.0 // indirect
	github.com/moby/sys/user v0.3.0 // indirect
	github.com/moby/sys/userns v0.1.0 // indirect
	github.com/mrunalp/fileutils v0.5.1 // indirect
	github.com/opencontainers/selinux v1.13.1 // indirect
	github.com/pmezard/go-difflib v1.0.0 // indirect
	github.com/russross/blackfriday/v2 v2.1.0 // indirect
	github.com/stretchr/objx v0.5.2 // indirect
	github.com/vishvananda/netns v0.0.4 // indirect
	golang.org/x/net v0.55.0 // indirect
	golang.org/x/text v0.37.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20260414002931-afd174a4e478 // indirect
	gopkg.in/check.v1 v1.0.0-20180628173108-788fd7840127 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
)

replace github.com/godbus/dbus => github.com/godbus/dbus/v5 v5.0.3

replace github.com/w7panel/sysrunc/pkg/fsPolicy => ../pkg/fsPolicy

replace github.com/w7panel/sysrunc/pkg/ipc => ../pkg/ipc

replace github.com/w7panel/sysrunc/pkg/formatter => ../pkg/formatter

replace github.com/w7panel/sysrunc/pkg/linuxUtils => ../pkg/linuxUtils

replace github.com/w7panel/sysrunc/pkg/utils => ../pkg/utils

replace github.com/w7panel/sysrunc/pkg/capability => ../pkg/capability

replace github.com/w7panel/sysrunc/pkg/pidfd => ../pkg/pidfd

replace bazil.org/fuse => ../third_party/bazil

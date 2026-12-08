# sysrunc

Kubernetes-focused system-container runtime based on Sysbox. The repository keeps the OCI runtime, FS service, IPC, shared libraries, admission webhook, snapshotter, Helm chart, and Kubernetes deployment scripts together.

The runtime starts from runc. A single `sysrunc` binary accepts
`sysrunc.io/fs` and `sysrunc.io/ticker` annotations; both default to `false`.
Go modules are wired through the root `go.work` file. Use Go 1.25
or newer and run `make build` to create the four binaries in `dist/bin/generic`.

To publish a release, push a version tag matching the Helm chart version, such as
`v0.1.7`. The workflow tests the Go modules, builds the complete installer image
for Linux amd64 from `deploy/Dockerfile.sysrunc-k3s`, and pushes it to
`ccr.ccs.tencentyun.com/afan-public/w7panel-sysrunc:<tag>`. It also packages
the Helm chart and attaches
only that chart package to the GitHub Release. The tag version is embedded in
the binaries. Manual workflow dispatch validates the image build and uploads
the chart as a workflow artifact without publishing a release or image.

The FS-enabled path is still under migration. Read [MIGRATION_STATUS.md](MIGRATION_STATUS.md)
before using it for system containers or deploying it to a cluster.

| Directory | Component |
| --- | --- |
| `runc` | OCI runtime |
| `fs`, `ipc`, `libs` | FS service and shared code |
| `admission`, `snapshotter` | Kubernetes admission and rootfs snapshotter |
| `charts`, `deploy` | Helm chart and Kubernetes installer files |

See [NOTICE](NOTICE) for source revisions and license information.

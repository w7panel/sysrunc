bazil.org/fuse -- Filesystems in Go
===================================

`bazil.org/fuse` is a Go library for writing FUSE userspace
filesystems.

It is a from-scratch implementation of the kernel-userspace
communication protocol, and does not use the C library from the
project called FUSE. `bazil.org/fuse` embraces Go fully for safety and
ease of programming.

Here’s how to get going:

    go get bazil.org/fuse

Website: http://bazil.org/fuse/

Github repository: https://github.com/bazil/fuse

API docs: http://godoc.org/bazil.org/fuse

Our thanks to Russ Cox for his fuse library, which this project is
based on.

## 本仓库维护范围

这是 Sysrunc 使用的 FUSE fork，保留 `bazil.org/fuse` 模块身份与原始许可证。只维护生产库及其测试辅助代码；不包含上游 CLI、示例、文档生成产物和已不匹配 fork 接口的基准程序。根 workspace 通过 replace 引用此目录，单独检查时使用 `GOWORK=off go test -run '^$' ./...`。真实挂载测试需要 `/dev/fuse` 和相应权限。

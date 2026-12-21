//
// Copyright 2019-2020 Nestybox, Inc.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//    https://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package sysruncFsGrpc

import (
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"path"
	"time"

	pb "github.com/w7panel/sysrunc/ipc/api/fs/v1"

	"golang.org/x/sys/unix"
	"google.golang.org/grpc"
	grpcCodes "google.golang.org/grpc/codes"
	"google.golang.org/grpc/reflection"
	grpcStatus "google.golang.org/grpc/status"
)

//
// File dealing with sysrunc-fs external communication
// (ipc) logic.
//

const sysFsGrpcSockAddr = "/run/sysrunc/sysfs.sock"

type Callback func(context.Context, *ContainerData) error

type Handlers struct {
	PreRegister Callback
	Register    Callback
	Mount       Callback
	Update      Callback
	Unregister  Callback
}

type Server struct {
	pb.UnimplementedSysruncLifecycleV1Server
	server   *grpc.Server
	handlers Handlers
}

func NewServer(handlers Handlers) *Server {
	if err := os.RemoveAll(sysFsGrpcSockAddr); err != nil {
		return nil
	}

	if err := os.MkdirAll(path.Dir(sysFsGrpcSockAddr), 0700); err != nil {
		return nil
	}

	return &Server{server: grpc.NewServer(), handlers: handlers}
}

func (s *Server) Init() error {

	lis, err := net.Listen("unix", sysFsGrpcSockAddr)
	if err != nil {
		return fmt.Errorf("failed to listen: %v", err)
	}

	if err := os.Chmod(sysFsGrpcSockAddr, 0600); err != nil {
		return fmt.Errorf("failed to chmod %s: %v", sysFsGrpcSockAddr, err)
	}

	// Initializing grpc server
	grpcServer := s.server
	pb.RegisterSysruncLifecycleV1Server(grpcServer, s)

	// Register reflection service on gRPC server.
	reflection.Register(grpcServer)
	if err := grpcServer.Serve(rootPeerListener{Listener: lis}); err != nil {
		log.Fatalf("failed to serve: %v", err)
	}

	return nil
}

// The socket is only writable by root. Check the kernel's peer credentials as
// well, so a passed or inherited socket descriptor cannot bypass that policy.
type rootPeerListener struct{ net.Listener }

func (l rootPeerListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		uid, err := unixPeerUID(conn)
		if err == nil && uid == 0 {
			return conn, nil
		}
		_ = conn.Close()
	}
}

func unixPeerUID(conn net.Conn) (uint32, error) {
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return 0, fmt.Errorf("FS RPC requires a Unix connection")
	}
	raw, err := unixConn.SyscallConn()
	if err != nil {
		return 0, err
	}
	var uid uint32
	var socketErr error
	if err := raw.Control(func(fd uintptr) {
		cred, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		if err != nil {
			socketErr = err
			return
		}
		uid = cred.Uid
	}); err != nil {
		return 0, err
	}
	return uid, socketErr
}

func (s *Server) GetAddr() string {
	return sysFsGrpcSockAddr
}

func (s *Server) runLifecycleCallback(ctx context.Context, cb Callback, data *ContainerData) (*pb.Response, error) {
	if data.Id == "" {
		return nil, grpcStatus.Error(grpcCodes.InvalidArgument, "container id is required")
	}
	if cb == nil {
		return nil, grpcStatus.Error(grpcCodes.Unimplemented, "lifecycle callback unavailable")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := cb(ctx, data); err != nil {
		return &pb.Response{Success: false}, err
	}
	return &pb.Response{Success: true}, nil
}

func (s *Server) PreRegister(ctx context.Context, req *pb.PreRegisterRequest) (*pb.Response, error) {
	if req == nil {
		return nil, grpcStatus.Error(grpcCodes.InvalidArgument, "request is required")
	}
	return s.runLifecycleCallback(ctx, s.handlers.PreRegister, &ContainerData{Id: req.Id, Netns: req.Netns})
}

func (s *Server) Register(ctx context.Context, req *pb.RegisterRequest) (*pb.Response, error) {
	if req == nil || req.InitPid <= 0 || req.InitStartTime == 0 || req.Ctime == nil {
		return nil, grpcStatus.Error(grpcCodes.InvalidArgument, "container process identity is required")
	}
	var ctime time.Time
	if req.Ctime != nil {
		ctime = req.Ctime.AsTime()
	}
	return s.runLifecycleCallback(ctx, s.handlers.Register, &ContainerData{
		Id: req.Id, InitPid: req.InitPid, InitStartTime: req.InitStartTime, Ctime: ctime,
		UidFirst: req.UidFirst, UidSize: req.UidSize, GidFirst: req.GidFirst, GidSize: req.GidSize,
		ProcRoPaths: req.ProcRoPaths, ProcMaskPaths: req.ProcMaskPaths,
		CgroupData: req.CgroupData, Pidns: req.Pidns, Ticker: req.Ticker,
	})
}

func (s *Server) Mount(ctx context.Context, req *pb.MountRequest) (*pb.Response, error) {
	if req == nil || req.InitPid <= 0 || req.InitStartTime == 0 {
		return nil, grpcStatus.Error(grpcCodes.InvalidArgument, "container mount identity is required")
	}
	special, err := encodeSpecialMounts(req.SpecialMounts)
	if err != nil {
		return nil, grpcStatus.Errorf(grpcCodes.InvalidArgument, "invalid special mounts: %v", err)
	}
	return s.runLifecycleCallback(ctx, s.handlers.Mount, &ContainerData{
		Id: req.Id, InitPid: req.InitPid, InitStartTime: req.InitStartTime,
		RootReadonly: req.RootReadonly, Sysctl: req.Sysctl,
		SpecialMounts: special, FuseEnabled: req.FuseEnabled,
	})
}

func (s *Server) Update(ctx context.Context, req *pb.UpdateRequest) (*pb.Response, error) {
	if req == nil || req.InitPid <= 0 || req.InitStartTime == 0 || req.Ctime == nil {
		return nil, grpcStatus.Error(grpcCodes.InvalidArgument, "container process identity and update time are required")
	}
	var ctime time.Time
	if req.Ctime != nil {
		ctime = req.Ctime.AsTime()
	}
	return s.runLifecycleCallback(ctx, s.handlers.Update, &ContainerData{
		Id: req.Id, InitPid: req.InitPid, InitStartTime: req.InitStartTime, Ctime: ctime,
	})
}

func (s *Server) Unregister(ctx context.Context, req *pb.UnregisterRequest) (*pb.Response, error) {
	if req == nil || req.InitPid <= 0 || req.InitStartTime == 0 {
		return nil, grpcStatus.Error(grpcCodes.InvalidArgument, "container process identity is required")
	}
	return s.runLifecycleCallback(ctx, s.handlers.Unregister, &ContainerData{
		Id: req.Id, InitPid: req.InitPid, InitStartTime: req.InitStartTime,
	})
}

// Stop drains in-flight registrations before a restart checkpoint.
func (s *Server) Stop() { s.server.GracefulStop() }

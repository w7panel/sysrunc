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

	pb "github.com/w7panel/sysrunc/pkg/ipc/api/fs/v1"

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

const ProtocolVersion uint32 = 1

type Handlers struct {
	PreRegister func(context.Context, *pb.PreRegisterRequest) error
	Register    func(context.Context, *pb.RegisterRequest) error
	Mount       func(context.Context, *pb.MountRequest) error
	Update      func(context.Context, *pb.UpdateRequest) error
	Unregister  func(context.Context, *pb.UnregisterRequest) error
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

func runLifecycleCallback[T any](ctx context.Context, id string, version uint32, cb func(context.Context, *T) error, req *T) (*pb.Response, error) {
	if version != ProtocolVersion {
		return nil, grpcStatus.Errorf(grpcCodes.FailedPrecondition, "unsupported FS lifecycle protocol version %d", version)
	}
	if id == "" {
		return nil, grpcStatus.Error(grpcCodes.InvalidArgument, "container id is required")
	}
	if cb == nil {
		return nil, grpcStatus.Error(grpcCodes.Unimplemented, "lifecycle callback unavailable")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := cb(ctx, req); err != nil {
		return &pb.Response{Success: false}, err
	}
	return &pb.Response{Success: true}, nil
}

func (s *Server) PreRegister(ctx context.Context, req *pb.PreRegisterRequest) (*pb.Response, error) {
	if req == nil {
		return nil, grpcStatus.Error(grpcCodes.InvalidArgument, "request is required")
	}
	return runLifecycleCallback(ctx, req.Id, req.ProtocolVersion, s.handlers.PreRegister, req)
}

func (s *Server) Register(ctx context.Context, req *pb.RegisterRequest) (*pb.Response, error) {
	if req == nil || req.InitPid <= 0 || req.InitStartTime == 0 || req.Ctime == nil {
		return nil, grpcStatus.Error(grpcCodes.InvalidArgument, "container process identity is required")
	}
	return runLifecycleCallback(ctx, req.Id, req.ProtocolVersion, s.handlers.Register, req)
}

func (s *Server) Mount(ctx context.Context, req *pb.MountRequest) (*pb.Response, error) {
	if req == nil || req.InitPid <= 0 || req.InitStartTime == 0 {
		return nil, grpcStatus.Error(grpcCodes.InvalidArgument, "container mount identity is required")
	}
	return runLifecycleCallback(ctx, req.Id, req.ProtocolVersion, s.handlers.Mount, req)
}

func (s *Server) Update(ctx context.Context, req *pb.UpdateRequest) (*pb.Response, error) {
	if req == nil || req.InitPid <= 0 || req.InitStartTime == 0 || req.Ctime == nil {
		return nil, grpcStatus.Error(grpcCodes.InvalidArgument, "container process identity and update time are required")
	}
	return runLifecycleCallback(ctx, req.Id, req.ProtocolVersion, s.handlers.Update, req)
}

func (s *Server) Unregister(ctx context.Context, req *pb.UnregisterRequest) (*pb.Response, error) {
	if req == nil || req.InitPid <= 0 || req.InitStartTime == 0 {
		return nil, grpcStatus.Error(grpcCodes.InvalidArgument, "container process identity is required")
	}
	return runLifecycleCallback(ctx, req.Id, req.ProtocolVersion, s.handlers.Unregister, req)
}

// Stop drains in-flight registrations before a restart checkpoint.
func (s *Server) Stop() { s.server.GracefulStop() }

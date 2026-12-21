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

	pb "github.com/w7panel/sysrunc/ipc/sysruncFsGrpc/protocol"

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

const (
	Unknown MessageType = iota
	ContainerPreRegisterMessage
	ContainerRegisterMessage
	ContainerUnregisterMessage
	ContainerUpdateMessage
	ContainerMountMessage
	MaxSupportedMessage
)

var messageTypeStrings = [...]string{
	"Unknown",
	"ContainerPreRegister",
	"ContainerRegister",
	"ContainerUnregister",
	"ContainerUpdate",
	"ContainerMount",
}

type MessageType uint16

type Callback func(context.Context, *ContainerData) error

type CallbacksMap = map[MessageType]Callback

type Server struct {
	pb.UnimplementedSysruncLifecycleV1Server
	server    *grpc.Server
	Callbacks CallbacksMap
}

func NewServer(cb *CallbacksMap) *Server {

	if cb == nil {
		return nil
	}

	if err := os.RemoveAll(sysFsGrpcSockAddr); err != nil {
		return nil
	}

	if err := os.MkdirAll(path.Dir(sysFsGrpcSockAddr), 0700); err != nil {
		return nil
	}

	newServer := &Server{
		server:    grpc.NewServer(),
		Callbacks: make(map[MessageType]Callback),
	}

	for ctype, cval := range *cb {
		newServer.Callbacks[ctype] = cval
	}

	return newServer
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
	if err := grpcServer.Serve(lis); err != nil {
		log.Fatalf("failed to serve: %v", err)
	}

	return nil
}

func (s *Server) GetAddr() string {
	return sysFsGrpcSockAddr
}

// TODO: To be implemented in the future if needed.
func (s *Server) CallbackRegister(c *Callback) {

}

// TODO: To be implemented in the future if needed.
func (s *Server) CallbackUnregister(c *Callback) {

}

func (s *Server) runLifecycleCallback(ctx context.Context, mtype MessageType, data *ContainerData) (*pb.Response, error) {
	if data.Id == "" {
		return nil, grpcStatus.Error(grpcCodes.InvalidArgument, "container id is required")
	}
	cb, ok := s.Callbacks[mtype]
	if !ok {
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
	return s.runLifecycleCallback(ctx, ContainerPreRegisterMessage, &ContainerData{Id: req.Id, Netns: req.Netns})
}

func (s *Server) Register(ctx context.Context, req *pb.RegisterRequest) (*pb.Response, error) {
	if req == nil || req.InitPid <= 0 || req.InitStartTime == 0 || req.Ctime == nil {
		return nil, grpcStatus.Error(grpcCodes.InvalidArgument, "container process identity is required")
	}
	var ctime time.Time
	if req.Ctime != nil {
		ctime = req.Ctime.AsTime()
	}
	return s.runLifecycleCallback(ctx, ContainerRegisterMessage, &ContainerData{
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
	return s.runLifecycleCallback(ctx, ContainerMountMessage, &ContainerData{
		Id: req.Id, InitPid: req.InitPid, InitStartTime: req.InitStartTime,
		RootReadonly: req.RootReadonly, Sysctl: req.Sysctl,
		SpecialMounts: req.SpecialMounts, FuseEnabled: req.FuseEnabled,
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
	return s.runLifecycleCallback(ctx, ContainerUpdateMessage, &ContainerData{
		Id: req.Id, InitPid: req.InitPid, InitStartTime: req.InitStartTime, Ctime: ctime,
	})
}

func (s *Server) Unregister(ctx context.Context, req *pb.UnregisterRequest) (*pb.Response, error) {
	if req == nil || req.InitPid <= 0 || req.InitStartTime == 0 {
		return nil, grpcStatus.Error(grpcCodes.InvalidArgument, "container process identity is required")
	}
	return s.runLifecycleCallback(ctx, ContainerUnregisterMessage, &ContainerData{
		Id: req.Id, InitPid: req.InitPid, InitStartTime: req.InitStartTime,
	})
}

// Stop drains in-flight registrations before a restart checkpoint.
func (s *Server) Stop() { s.server.GracefulStop() }

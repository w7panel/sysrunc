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

type Callback func(client interface{}, c *ContainerData) error

type CallbacksMap = map[MessageType]Callback

type Server struct {
	pb.UnimplementedSysruncStateChannelServer
	server    *grpc.Server
	Ctx       interface{}
	Callbacks CallbacksMap
}

func NewServer(ctx interface{}, cb *CallbacksMap) *Server {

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
		Ctx:       ctx,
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
	pb.RegisterSysruncStateChannelServer(grpcServer, s)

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

func (s *Server) ContainerPreRegistration(
	ctx context.Context, data *pb.ContainerData) (*pb.Response, error) {

	return s.executeCallback(ContainerPreRegisterMessage, data)
}

func (s *Server) ContainerRegistration(
	ctx context.Context, data *pb.ContainerData) (*pb.Response, error) {

	return s.executeCallback(ContainerRegisterMessage, data)
}

func (s *Server) ContainerMount(
	ctx context.Context, data *pb.ContainerData) (*pb.Response, error) {
	if data == nil || data.Id == "" || data.InitPid <= 0 {
		return &pb.Response{Success: false}, grpcStatus.Error(grpcCodes.InvalidArgument, "invalid container mount identity")
	}
	cb, ok := s.Callbacks[ContainerMountMessage]
	if !ok {
		return &pb.Response{Success: false}, grpcStatus.Error(grpcCodes.Unimplemented, "container mount callback unavailable")
	}
	if err := cb(s.Ctx, &ContainerData{Id: data.Id, InitPid: data.InitPid, RootReadonly: data.RootReadonly, Sysctl: data.Sysctl, SpecialMounts: data.SpecialMounts, FuseEnabled: data.FuseEnabled}); err != nil {
		return &pb.Response{Success: false}, err
	}
	return &pb.Response{Success: true}, nil
}

func (s *Server) ContainerUnregistration(
	ctx context.Context, data *pb.ContainerData) (*pb.Response, error) {

	return s.executeCallback(ContainerUnregisterMessage, data)
}

func (s *Server) ContainerUpdate(
	ctx context.Context, data *pb.ContainerData) (*pb.Response, error) {

	return s.executeCallback(ContainerUpdateMessage, data)
}

func (s *Server) executeCallback(mtype MessageType,
	data *pb.ContainerData) (*pb.Response, error) {

	// Sanity-check data field here to avoid doing it in server backend.
	if data == nil {
		return &pb.Response{Success: false},
			grpcStatus.Error(grpcCodes.InvalidArgument, "Invalid data field")
	}

	// Obtain the associated callback matching this incoming request.
	cb, ok := s.Callbacks[mtype]
	if !ok {
		return &pb.Response{Success: false},
			grpcStatus.Errorf(
				grpcCodes.Unimplemented,
				"Method type %v not implemented",
				mtype,
			)
	}

	// Transform received payload to a grpc/protobuf-agnostic message.
	cont, err := pbDatatoContainerData(data)
	if err != nil {
		return &pb.Response{Success: false}, err
	}

	err = (cb)(s.Ctx, cont)
	if err != nil {
		return &pb.Response{Success: false}, err
	}

	return &pb.Response{Success: true}, nil
}

// Stop drains in-flight registrations before a restart checkpoint.
func (s *Server) Stop() { s.server.GracefulStop() }

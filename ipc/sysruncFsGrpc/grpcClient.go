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
	"net"
	"sync"
	"time"

	pb "github.com/w7panel/sysrunc/ipc/api/fs/v1"
	"github.com/w7panel/sysrunc/libs/formatter"
	"google.golang.org/grpc"

	"github.com/sirupsen/logrus"
)

var grpcTimeout time.Duration = 20 * time.Second

var clientConn struct {
	sync.Mutex
	conn *grpc.ClientConn
}

func unixConnect(addr string, t time.Duration) (net.Conn, error) {
	unixAddr, err := net.ResolveUnixAddr("unix", addr)
	if err != nil {
		return nil, err
	}
	conn, err := net.DialUnix("unix", nil, unixAddr)
	return conn, err
}

// Establishes a gRPC connection to sysrunc-fs.
func connect() (*grpc.ClientConn, error) {
	clientConn.Lock()
	defer clientConn.Unlock()
	if clientConn.conn != nil {
		return clientConn.conn, nil
	}
	// A ClientConn reconnects when the FS daemon restarts. Keep one channel for
	// the lifetime of this runtime process rather than dialing every phase.
	conn, err := grpc.Dial(
		sysFsGrpcSockAddr,
		grpc.WithInsecure(),
		grpc.WithDialer(unixConnect),
	)
	if err != nil {
		return nil, err
	}
	clientConn.conn = conn
	return conn, nil
}

func invokeLifecycle(ctx context.Context, conn *grpc.ClientConn, method string, request, response interface{}) error {
	return conn.Invoke(ctx, "/protobuf.SysruncLifecycleV1/"+method, request, response)
}

// Pre-registers container creation in sysrunc-fs. Notice that this
// is a blocking call that can potentially have a minor impact
// on container's boot-up speed.
func SendContainerPreRegistration(data *pb.PreRegisterRequest) (err error) {
	data.ProtocolVersion = ProtocolVersion
	// Set up the sysrunc-fs pipeline.
	conn, err := connect()
	if err != nil {
		return fmt.Errorf("failed to connect with sysrunc-fs: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), grpcTimeout)
	defer cancel()

	err = invokeLifecycle(ctx, conn, "PreRegister", data, &pb.Response{})
	if err != nil {
		logrus.Warningf("Container %s pre-registration error: %s",
			formatter.ContainerID{data.Id}, err)
		return fmt.Errorf("failed to pre-register container with sysrunc-fs: %v", err)
	}

	return nil
}

// Registers container creation in sysrunc-fs.
func SendContainerRegistration(data *pb.RegisterRequest) (err error) {
	data.ProtocolVersion = ProtocolVersion
	// Set up the sysrunc-fs pipeline.
	conn, err := connect()
	if err != nil {
		return fmt.Errorf("failed to connect with sysrunc-fs: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), grpcTimeout)
	defer cancel()

	err = invokeLifecycle(ctx, conn, "Register", data, &pb.Response{})
	if err != nil {
		logrus.Warningf("Container %s registration error: %s",
			formatter.ContainerID{data.Id}, err)
		return fmt.Errorf("failed to register container with sysrunc-fs: %v", err)
	}

	return nil
}

// Requests FS to attach its virtual files after the container rootfs is ready.
func SendContainerMount(data *pb.MountRequest) error {
	data.ProtocolVersion = ProtocolVersion
	conn, err := connect()
	if err != nil {
		return fmt.Errorf("failed to connect with sysrunc-fs: %v", err)
	}
	timeout := grpcTimeout
	if data.SpecialMounts != nil {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return invokeLifecycle(ctx, conn, "Mount", data, &pb.Response{})
}

// Unregisters container from sysrunc-fs.
func SendContainerUnregistration(data *pb.UnregisterRequest) (err error) {
	data.ProtocolVersion = ProtocolVersion
	// Set up the sysrunc-fs pipeline.
	conn, err := connect()
	if err != nil {
		return fmt.Errorf("failed to connect with sysrunc-fs: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), grpcTimeout)
	defer cancel()

	err = invokeLifecycle(ctx, conn, "Unregister", data, &pb.Response{})
	if err != nil {
		return fmt.Errorf("failed to unregister container with sysrunc-fs: %v", err)
	}

	return nil
}

// Sends a container-update message to sysrunc-fs. At this point, we are
// only utilizing this message for a particular case, update the container
// creation-time attribute, but this function can serve more general purposes
// in the future.
func SendContainerUpdate(data *pb.UpdateRequest) (err error) {
	data.ProtocolVersion = ProtocolVersion
	// Set up the sysrunc-fs pipeline.
	conn, err := connect()
	if err != nil {
		return fmt.Errorf("failed to connect with sysrunc-fs: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), grpcTimeout)
	defer cancel()

	err = invokeLifecycle(ctx, conn, "Update", data, &pb.Response{})
	if err != nil {
		logrus.Warningf("Container %s update error: %s",
			formatter.ContainerID{data.Id}, err)
		return fmt.Errorf("failed to send container-update message to sysrunc-fs: %w", err)
	}

	return nil
}

package sysruncFsGrpc

import (
	"context"
	"net"
	"testing"
	"time"

	pb "github.com/w7panel/sysrunc/ipc/sysruncFsGrpc/protocol"
	"google.golang.org/grpc"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestContainerMountRPC(t *testing.T) {
	listener := bufconn.Listen(4096)
	server := grpc.NewServer()
	called := false
	callbacks := CallbacksMap{ContainerMountMessage: func(_ context.Context, data *ContainerData) error {
		called = data.Id == "c1" && data.InitPid == 123 && data.Sysctl["net.ipv4.ip_forward"] == "1" && data.SpecialMounts == `{"paths":["/var/lib/kubelet"]}` && !data.FuseEnabled
		return nil
	}}
	pb.RegisterSysruncLifecycleV1Server(server, &Server{Callbacks: callbacks})
	go server.Serve(listener)
	defer server.Stop()
	defer listener.Close()
	conn, err := grpc.DialContext(context.Background(), "bufnet", grpc.WithInsecure(),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := invokeLifecycle(context.Background(), conn, "Mount",
		&pb.MountRequest{Id: "c1", InitPid: 123, InitStartTime: 456, Sysctl: map[string]string{"net.ipv4.ip_forward": "1"}, SpecialMounts: `{"paths":["/var/lib/kubelet"]}`}, &pb.Response{}); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("FS mount callback did not receive the container identity")
	}
}

func TestRegisterPreservesProcessIdentity(t *testing.T) {
	want := &pb.RegisterRequest{Id: "c1", InitPid: 123, InitStartTime: 456,
		Ctime: timestamppb.New(time.Unix(1234, 0)), CgroupData: "0::/test\n", Pidns: "pid:[42]"}
	called := false
	server := &Server{Callbacks: CallbacksMap{ContainerRegisterMessage: func(_ context.Context, data *ContainerData) error {
		called = true
		if data.Id != want.Id || data.InitPid != want.InitPid || data.InitStartTime != want.InitStartTime ||
			data.CgroupData != want.CgroupData || data.Pidns != want.Pidns || !data.Ctime.Equal(want.Ctime.AsTime()) {
			t.Fatalf("registration identity changed: %#v", data)
		}
		return nil
	}}}
	if _, err := server.Register(context.Background(), want); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("register callback was not called")
	}
}

func TestLifecycleRejectsMissingProcessIdentityAndCancelledMount(t *testing.T) {
	called := false
	server := &Server{Callbacks: CallbacksMap{
		ContainerRegisterMessage: func(context.Context, *ContainerData) error { called = true; return nil },
		ContainerMountMessage:    func(context.Context, *ContainerData) error { called = true; return nil },
	}}
	if _, err := server.Register(context.Background(), &pb.RegisterRequest{Id: "c1", InitPid: 123}); err == nil {
		t.Fatal("registration accepted missing process start time")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := server.Mount(ctx, &pb.MountRequest{Id: "c1", InitPid: 123, InitStartTime: 456}); err == nil {
		t.Fatal("mount accepted a cancelled request")
	}
	if called {
		t.Fatal("callback ran for an invalid lifecycle request")
	}
}

package sysruncFsGrpc

import (
	"context"
	"net"
	"testing"

	pb "github.com/w7panel/sysrunc/ipc/sysruncFsGrpc/protocol"
	"google.golang.org/grpc"
	"google.golang.org/grpc/test/bufconn"
)

func TestContainerMountRPC(t *testing.T) {
	listener := bufconn.Listen(4096)
	server := grpc.NewServer()
	called := false
	callbacks := CallbacksMap{ContainerMountMessage: func(_ interface{}, data *ContainerData) error {
		called = data.Id == "c1" && data.InitPid == 123 && data.Sysctl["net.ipv4.ip_forward"] == "1" && data.SpecialMounts == `{"paths":["/var/lib/kubelet"]}` && !data.FuseEnabled
		return nil
	}}
	pb.RegisterSysruncStateChannelServer(server, &Server{Callbacks: callbacks})
	go server.Serve(listener)
	defer server.Stop()
	defer listener.Close()
	conn, err := grpc.DialContext(context.Background(), "bufnet", grpc.WithInsecure(),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := invokeStateChannel(context.Background(), conn, "ContainerMount",
		&pb.ContainerData{Id: "c1", InitPid: 123, Sysctl: map[string]string{"net.ipv4.ip_forward": "1"}, SpecialMounts: `{"paths":["/var/lib/kubelet"]}`}, &pb.Response{}); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("FS mount callback did not receive the container identity")
	}
}

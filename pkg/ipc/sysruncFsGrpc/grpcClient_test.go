package sysruncFsGrpc

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	pb "github.com/w7panel/sysrunc/pkg/ipc/api/fs/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestContainerMountRPC(t *testing.T) {
	listener := bufconn.Listen(4096)
	server := grpc.NewServer()
	called := false
	handlers := Handlers{Mount: func(_ context.Context, data *pb.MountRequest) error {
		called = data.Id == "c1" && data.InitPid == 123 && data.Sysctl["net.ipv4.ip_forward"] == "1" && data.SpecialMounts != nil && len(data.SpecialMounts.Paths) == 1 && data.SpecialMounts.Paths[0] == "/var/lib/kubelet" && !data.FuseEnabled
		return nil
	}}
	pb.RegisterSysruncLifecycleV1Server(server, &Server{handlers: handlers})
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
		&pb.MountRequest{Id: "c1", InitPid: 123, InitStartTime: 456, ProtocolVersion: ProtocolVersion, Sysctl: map[string]string{"net.ipv4.ip_forward": "1"}, SpecialMounts: &pb.SpecialMountConfig{Paths: []string{"/var/lib/kubelet"}}}, &pb.Response{}); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("FS mount callback did not receive the container identity")
	}
}

func TestRegisterPreservesProcessIdentity(t *testing.T) {
	want := &pb.RegisterRequest{Id: "c1", InitPid: 123, InitStartTime: 456, ProtocolVersion: ProtocolVersion,
		Ctime: timestamppb.New(time.Unix(1234, 0)), CgroupData: "0::/test\n", Pidns: "pid:[42]"}
	called := false
	server := &Server{handlers: Handlers{Register: func(_ context.Context, data *pb.RegisterRequest) error {
		called = true
		if data.Id != want.Id || data.InitPid != want.InitPid || data.InitStartTime != want.InitStartTime ||
			data.CgroupData != want.CgroupData || data.Pidns != want.Pidns || !data.Ctime.AsTime().Equal(want.Ctime.AsTime()) {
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

func TestLifecycleRejectsUnsupportedProtocolVersion(t *testing.T) {
	called := false
	server := &Server{handlers: Handlers{
		PreRegister: func(context.Context, *pb.PreRegisterRequest) error { called = true; return nil },
		Register:    func(context.Context, *pb.RegisterRequest) error { called = true; return nil },
		Mount:       func(context.Context, *pb.MountRequest) error { called = true; return nil },
		Update:      func(context.Context, *pb.UpdateRequest) error { called = true; return nil },
		Unregister:  func(context.Context, *pb.UnregisterRequest) error { called = true; return nil },
	}}
	for _, version := range []uint32{0, 2} {
		requests := []struct {
			name string
			call func() error
		}{
			{"pre-register", func() error {
				_, err := server.PreRegister(context.Background(), &pb.PreRegisterRequest{Id: "c1", ProtocolVersion: version})
				return err
			}},
			{"register", func() error {
				_, err := server.Register(context.Background(), &pb.RegisterRequest{Id: "c1", InitPid: 123, InitStartTime: 456, Ctime: timestamppb.Now(), ProtocolVersion: version})
				return err
			}},
			{"mount", func() error {
				_, err := server.Mount(context.Background(), &pb.MountRequest{Id: "c1", InitPid: 123, InitStartTime: 456, ProtocolVersion: version})
				return err
			}},
			{"update", func() error {
				_, err := server.Update(context.Background(), &pb.UpdateRequest{Id: "c1", InitPid: 123, InitStartTime: 456, Ctime: timestamppb.Now(), ProtocolVersion: version})
				return err
			}},
			{"unregister", func() error {
				_, err := server.Unregister(context.Background(), &pb.UnregisterRequest{Id: "c1", InitPid: 123, InitStartTime: 456, ProtocolVersion: version})
				return err
			}},
		}
		for _, request := range requests {
			t.Run(request.name, func(t *testing.T) {
				if code := status.Code(request.call()); code != codes.FailedPrecondition {
					t.Fatalf("version %d returned %v, want FailedPrecondition", version, code)
				}
			})
		}
	}
	if called {
		t.Fatal("invalid lifecycle protocol reached a callback")
	}
}

func TestLifecycleRejectsMissingProcessIdentityAndCancelledMount(t *testing.T) {
	called := false
	server := &Server{handlers: Handlers{
		Register: func(context.Context, *pb.RegisterRequest) error { called = true; return nil },
		Mount:    func(context.Context, *pb.MountRequest) error { called = true; return nil },
	}}
	if _, err := server.Register(context.Background(), &pb.RegisterRequest{Id: "c1", InitPid: 123}); err == nil {
		t.Fatal("registration accepted missing process start time")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := server.Mount(ctx, &pb.MountRequest{Id: "c1", InitPid: 123, InitStartTime: 456, ProtocolVersion: ProtocolVersion}); err != context.Canceled {
		t.Fatalf("cancelled mount returned %v, want context.Canceled", err)
	}
	if called {
		t.Fatal("callback ran for an invalid lifecycle request")
	}
}

func TestSpecialMountConfigPreservesHandoffIdentity(t *testing.T) {
	raw := `{"containerName":"app","volumeName":"rootfs","layerPath":"containers/app","imageRoot":"/image","podUID":"pod-1","paths":["/var/lib/kubelet","/srv/data"]}`
	config, err := DecodeSpecialMounts(raw)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := EncodeSpecialMounts(config)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(encoded, `"podUID":"pod-1"`) || !strings.Contains(encoded, `"layerPath":"containers/app"`) ||
		!strings.Contains(encoded, `"/srv/data"`) {
		t.Fatalf("special mount handoff changed: %s", encoded)
	}
}

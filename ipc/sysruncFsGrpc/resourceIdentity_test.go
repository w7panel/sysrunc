package sysruncFsGrpc

import (
	"testing"

	"github.com/golang/protobuf/proto"
	pb "github.com/w7panel/sysrunc/ipc/sysruncFsGrpc/protocol"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func TestRegisterResourceIdentityRoundTrip(t *testing.T) {
	want := &pb.RegisterRequest{Id: "seeded", InitPid: 123, InitStartTime: 456,
		CgroupData: "0::/containers/test\n", Pidns: "pid:[123]"}
	raw, err := proto.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var got pb.RegisterRequest
	if err := proto.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Id != want.Id || got.InitPid != want.InitPid || got.InitStartTime != want.InitStartTime ||
		got.CgroupData != want.CgroupData || got.Pidns != want.Pidns {
		t.Fatalf("registration identity changed in transit: %#v", &got)
	}
}

func TestLifecycleWireContract(t *testing.T) {
	service := pb.File_sysruncFsProtobuf_proto.Services().ByName(protoreflect.Name("SysruncLifecycleV1"))
	if service == nil || string(service.FullName()) != "protobuf.SysruncLifecycleV1" {
		t.Fatalf("lifecycle service missing: %v", service)
	}
	for _, method := range []string{"PreRegister", "Register", "Mount", "Update", "Unregister"} {
		if service.Methods().ByName(protoreflect.Name(method)) == nil {
			t.Fatalf("lifecycle method %s missing", method)
		}
	}
}

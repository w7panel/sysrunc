package nsenter

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/opencontainers/runc/libcontainer/utils"
	"golang.org/x/sys/unix"
)

func TestRequestTimeoutUnblocksBootstrapAndResponse(t *testing.T) {
	for _, phase := range []string{"bootstrap", "response", "rights"} {
		t.Run(phase, func(t *testing.T) {
			parent, child, err := utils.NewSockPair("timeout-test")
			if err != nil {
				t.Fatal(err)
			}
			defer parent.Close()
			defer child.Close()
			finish := boundRequestPipe(parent, 20*time.Millisecond)
			result := make(chan error, 1)
			go func() {
				switch phase {
				case "bootstrap":
					_, err = readNsenterPID(parent)
				case "response":
					err = (&NSenterEvent{}).processResponse(parent)
				case "rights":
					var n int
					n, _, _, _, err = unix.Recvmsg(int(parent.Fd()), make([]byte, 1), make([]byte, 64), 0)
					if n == 0 && err == nil {
						err = io.EOF
					}
				}
				result <- err
			}()
			select {
			case err := <-result:
				if err == nil {
					t.Fatal("无响应的 helper 不应成功")
				}
			case <-time.After(time.Second):
				t.Fatal("请求超时后仍阻塞")
			}
			if err := finish(); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("finish = %v", err)
			}
		})
	}
}

func TestFinishedRequestDoesNotShutdownPipe(t *testing.T) {
	parent, child, err := utils.NewSockPair("finished-test")
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	defer child.Close()
	finish := boundRequestPipe(parent, 20*time.Millisecond)
	if err := finish(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(40 * time.Millisecond)
	if _, err := child.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 1)
	if n, err := parent.Read(buf); n != 1 || err != nil || buf[0] != 1 {
		t.Fatalf("完成请求后 socket 被关闭: n=%d err=%v data=%v", n, err, buf)
	}
}

func TestResponseTimeoutClosesReceivedFD(t *testing.T) {
	parent, child, err := utils.NewSockPair("partial-response")
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	defer child.Close()
	file, err := os.CreateTemp(t.TempDir(), "passed-fd")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := unix.Sendmsg(int(child.Fd()), nil, unix.UnixRights(int(file.Fd())), nil, 0); err != nil {
		t.Fatal(err)
	}
	finish := boundRequestPipe(parent, 20*time.Millisecond)
	if err := (&NSenterEvent{}).processResponse(parent); err == nil {
		t.Fatal("收到 FD 后缺失 JSON 响应不应成功")
	}
	if err := finish(); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	copies := 0
	for _, entry := range entries {
		if target, _ := os.Readlink(filepath.Join("/proc/self/fd", entry.Name())); target == file.Name() {
			copies++
		}
	}
	if copies != 1 {
		t.Fatalf("响应超时后文件 FD 数量 = %d，期望 1", copies)
	}
}

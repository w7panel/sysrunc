// sysrunc-shim-proxy launches nested shims independently of the FS daemon.
package main

import (
	"fmt"
	systemd "github.com/coreos/go-systemd/daemon"
	"os"
	"os/signal"
	"syscall"

	"github.com/w7panel/sysrunc/fs/internal/shimproxy"
)

func run() error {
	if len(os.Args) > 1 {
		if os.Args[1] == "--shim-spawn" {
			return shimproxy.RunSpawn(os.Args[2:])
		}
		if len(os.Args) == 3 && os.Args[1] == "--import-legacy" {
			return shimproxy.ImportLegacy(os.Args[2])
		}
		return fmt.Errorf("unknown proxy arguments")
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(signals)
	proxy, err := shimproxy.Start(shimproxy.AllowedPeer)
	if err != nil {
		return err
	}
	defer proxy.Close()
	if _, err := systemd.SdNotify(false, systemd.SdNotifyReady); err != nil {
		return err
	}
	<-signals
	return nil
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

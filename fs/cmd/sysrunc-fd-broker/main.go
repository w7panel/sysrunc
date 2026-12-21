package main

import (
	"fmt"
	"os"

	systemd "github.com/coreos/go-systemd/daemon"
	"github.com/w7panel/sysrunc/fs/internal/seccomp"
)

func run(args []string) error {
	if len(args) == 2 && args[0] == "--handoff" {
		return seccomp.HandoffFDBrokerToSystemd(args[1])
	}
	if len(args) != 1 || args[0] == "" {
		return fmt.Errorf("usage: sysrunc-fd-broker [--handoff] SOCKET")
	}
	broker, err := seccomp.NewFDBroker(args[0])
	if err != nil {
		return err
	}
	defer broker.Close()
	if _, err := systemd.SdNotify(false, systemd.SdNotifyReady); err != nil {
		return err
	}
	return broker.Serve()
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

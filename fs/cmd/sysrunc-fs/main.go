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

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/w7panel/sysrunc/fs/domain"
	"github.com/w7panel/sysrunc/fs/fuse"
	"github.com/w7panel/sysrunc/fs/handler"
	"github.com/w7panel/sysrunc/fs/handler/implementations"
	"github.com/w7panel/sysrunc/fs/ipc"
	"github.com/w7panel/sysrunc/fs/mount"
	"github.com/w7panel/sysrunc/fs/nsenter"
	"github.com/w7panel/sysrunc/fs/process"
	"github.com/w7panel/sysrunc/fs/recovery"
	"github.com/w7panel/sysrunc/fs/seccomp"
	"github.com/w7panel/sysrunc/fs/state"
	"github.com/w7panel/sysrunc/fs/sysio"
	"github.com/w7panel/sysrunc/fs/worker"
	libutils "github.com/w7panel/sysrunc/libs/utils"

	systemd "github.com/coreos/go-systemd/daemon"

	"github.com/pkg/profile"
	"github.com/sirupsen/logrus"
	"github.com/urfave/cli"
)

const (
	sysruncRunDir    string = "/run/sysrunc"
	sysruncFsPidFile string = sysruncRunDir + "/sysfs.pid"
	usage            string = `sysrunc-fs file-system

sysrunc-fs is a daemon that emulates portions of the system container's
file system (e.g., procfs, sysfs). It's purpose is to make the
system container closely resemble a virtual host while ensuring
proper isolation.
`
)

// Globals to be populated at build time during Makefile processing.
var (
	edition  string // Sysbox Edition: CE or EE.
	version  string // extracted from VERSION file
	commitId string // latest sysrunc-fs' git commit-id
	builtAt  string // build time
	builtBy  string // build owner
)

// sysrunc-fs exit handler goroutine.
func exitHandler(
	signalChan chan os.Signal,
	fss domain.FuseServerServiceIface,
	profile interface{ Stop() },
	workers *worker.Supervisor) {

	var printStack = false

	s := <-signalChan

	logrus.Warnf("sysrunc-fs caught signal: %s", s)

	logrus.Info("Stopping (gracefully) ...")
	systemd.SdNotify(false, systemd.SdNotifyStopping)

	switch s {

	case syscall.SIGABRT:
		printStack = true

	case syscall.SIGINT:
		printStack = true

	case syscall.SIGQUIT:
		printStack = true

	case syscall.SIGSEGV:
		printStack = true
	}

	if printStack {
		// Buffer size = 1024 x 32, enough to hold every goroutine stack-trace.
		stacktrace := make([]byte, 32768)
		length := runtime.Stack(stacktrace, true)
		logrus.Warnf("\n\n%s\n", string(stacktrace[:length]))
	}

	// Destroy fuse-service and inner fuse-servers.
	fss.DestroyFuseService()
	workers.Close()

	// Stop cpu/mem profiling tasks.
	if profile != nil {
		profile.Stop()
	}

	// Deferring exit() to allow FUSE to dump unnmount() logs
	time.Sleep(2)

	// Delete pid file.
	if err := libutils.DestroyPidFile(sysruncFsPidFile); err != nil {
		logrus.Warnf("failed to destroy sysrunc-fs pid file: %v", err)
	}

	logrus.Info("Exiting ...")
	os.Exit(0)
}

// Run cpu / memory profiling collection.
func runProfiler(ctx *cli.Context) (interface{ Stop() }, error) {

	var prof interface{ Stop() }

	cpuProfOn := ctx.Bool("cpu-profiling")
	memProfOn := ctx.Bool("memory-profiling")

	// Cpu and Memory profiling options seem to be mutually exclused in pprof.
	if cpuProfOn && memProfOn {
		return nil, fmt.Errorf("Unsupported parameter combination: cpu and memory profiling")
	}

	// Typical / non-profiling case.
	if !(cpuProfOn || memProfOn) {
		return nil, nil
	}

	// Notice that 'NoShutdownHook' option is passed to profiler constructor to
	// avoid this one reacting to 'sigterm' signal arrival. IOW, we want
	// sysrunc-fs signal handler to be the one stopping all profiling tasks.

	if cpuProfOn {
		prof = profile.Start(
			profile.CPUProfile,
			profile.ProfilePath("."),
			profile.NoShutdownHook,
		)
	}

	if memProfOn {
		prof = profile.Start(
			profile.MemProfile,
			profile.ProfilePath("."),
			profile.NoShutdownHook,
		)
	}

	return prof, nil
}

func setupRunDir() error {
	if err := os.MkdirAll(sysruncRunDir, 0700); err != nil {
		return fmt.Errorf("failed to create %s: %s", sysruncRunDir, err)
	}
	return nil
}

// sysrunc-fs main function
func main() {
	if len(os.Args) == 3 && os.Args[1] == "--fd-broker-handoff" {
		if err := seccomp.HandoffFDBrokerToSystemd(os.Args[2]); err != nil {
			logrus.Fatal(err)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "--fd-broker" {
		broker, err := seccomp.NewFDBroker(os.Args[2])
		if err != nil {
			logrus.Fatal(err)
		}
		defer broker.Close()
		if _, err := systemd.SdNotify(false, systemd.SdNotifyReady); err != nil {
			logrus.Fatal(err)
		}
		if err := broker.Serve(); err != nil {
			logrus.Fatal(err)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "--worker" {
		repair := func(ctx context.Context, req worker.RepairRequest) ([]string, error) {
			devices := make([]recovery.Device, 0, len(req.Devices))
			for _, d := range req.Devices {
				devices = append(devices, recovery.Device{Major: d.Major, Minor: d.Minor})
			}
			return recovery.RepairMounts(ctx, req.PID, req.Root, req.ContainerID, devices)
		}
		if err := worker.RunWithRepair(context.Background(), worker.Role(os.Args[2]), os.Stdin, os.Stdout, nil, repair); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--recover-mount-helper" {
		if err := recovery.RunMountHelper(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			if errors.Is(err, syscall.ESRCH) {
				os.Exit(recovery.StaleTargetExitCode)
			}
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == recovery.ContainerMountHelperArg {
		if err := recovery.RunContainerMountHelper(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	app := cli.NewApp()
	app.Name = "sysrunc-fs"
	app.Usage = usage
	app.Version = version

	app.Flags = []cli.Flag{
		cli.StringFlag{Name: "seccomp-profile-root", Usage: "kubelet root directory for the generated localhost seccomp profile (default: existing standard and K3s roots)"},
		cli.DurationFlag{Name: "resource-cache-ttl", Value: 200 * time.Millisecond, Usage: "resource snapshot TTL (explicit setting also overrides uptime default)"},
		cli.BoolFlag{Name: "session-recovery", Usage: "enable same-boot recovery (requires systemd FD store or a Sysrunc FD broker, plus kernel BPF/BTF)"},
		cli.StringFlag{
			Name:  "mountpoint",
			Value: "/var/lib/sysruncfs",
			Usage: "mount-point location",
		},
		cli.BoolFlag{
			Name:  "allow-immutable-remounts",
			Usage: "sys container's initial mounts are considered immutable; this option allows them to be remounted from within the container (default: \"false\")",
		},
		cli.BoolTFlag{
			Name:  "allow-immutable-unmounts",
			Usage: "sys container's initial mounts are considered immutable; this option allows them to be unmounted from within the container (default: \"true\")",
		},
		cli.StringFlag{
			Name:  "seccomp-fd-release",
			Value: "proc-exit",
			Usage: "Policy to close syscall interception handles; allowed values are \"proc-exit\" and \"cont-exit\" (default = \"proc-exit\")",
		},
		cli.StringFlag{
			Name:  "log",
			Value: "",
			Usage: "log file path or empty string for stderr output (default: \"\")",
		},
		cli.StringFlag{
			Name:  "log-level",
			Value: "info",
			Usage: "log categories to include (debug, info, warning, error, fatal)",
		},
		cli.StringFlag{
			Name:  "log-format",
			Value: "text",
			Usage: "log format; must be json or text",
		},
		cli.BoolFlag{
			Name:   "ignore-handler-errors",
			Usage:  "ignore errors during procfs / sysfs node interactions (testing purposes)",
			Hidden: true,
		},
		cli.BoolFlag{
			Name:   "cpu-profiling",
			Usage:  "enable cpu-profiling data collection",
			Hidden: true,
		},
		cli.BoolFlag{
			Name:   "memory-profiling",
			Usage:  "enable memory-profiling data collection",
			Hidden: true,
		},
	}

	// show-version specialization.
	cli.VersionPrinter = func(c *cli.Context) {
		fmt.Printf("sysrunc-fs\n"+
			"\tedition: \t%s\n"+
			"\tversion: \t%s\n"+
			"\tcommit: \t%s\n"+
			"\tbuilt at: \t%s\n"+
			"\tbuilt by: \t%s\n",
			edition, c.App.Version, commitId, builtAt, builtBy)
	}

	// Nsenter command to allow 'rexec' functionality.
	app.Commands = []cli.Command{
		{
			Name:  "nsenter",
			Usage: "Execute action within container namespaces",
			Action: func(c *cli.Context) error {
				// nsenter errors are passed back to sysrunc-fs via a pipe
				nsenter.Init()
				return nil
			},
		},
	}

	// Define 'debug' and 'log' settings.
	app.Before = func(ctx *cli.Context) error {

		// Random generator seed
		rand.Seed(time.Now().UnixNano())

		// Create/set the log-file destination.
		if path := ctx.GlobalString("log"); path != "" {
			f, err := os.OpenFile(
				path,
				os.O_CREATE|os.O_WRONLY|os.O_APPEND|os.O_SYNC,
				0666,
			)
			if err != nil {
				logrus.Fatalf(
					"Error opening log file %v: %v. Exiting ...",
					path, err,
				)
				return err
			}

			logrus.SetOutput(f)
			log.SetOutput(f)
		} else {
			logrus.SetOutput(os.Stderr)
			log.SetOutput(os.Stderr)
		}

		if logFormat := ctx.GlobalString("log-format"); logFormat == "json" {
			logrus.SetFormatter(&logrus.JSONFormatter{
				TimestampFormat: "2006-01-02 15:04:05",
			})
		} else {
			logrus.SetFormatter(&logrus.TextFormatter{
				TimestampFormat: "2006-01-02 15:04:05",
				FullTimestamp:   true,
			})
		}

		// Set desired log-level.
		if logLevel := ctx.GlobalString("log-level"); logLevel != "" {
			switch logLevel {
			case "debug":
				// Following instruction is to have Bazil's fuze-lib logs being
				// included into sysrunc-fs' log stream.
				flag.Set("fuse.debug", "true")
				logrus.SetLevel(logrus.DebugLevel)
			case "info":
				logrus.SetLevel(logrus.InfoLevel)
			case "warning":
				logrus.SetLevel(logrus.WarnLevel)
			case "error":
				logrus.SetLevel(logrus.ErrorLevel)
			case "fatal":
				logrus.SetLevel(logrus.FatalLevel)
			default:
				logrus.Fatalf(
					"log-level option '%v' not recognized. Exiting ...",
					logLevel,
				)
			}
		} else {
			// Set 'info' as our default log-level.
			logrus.SetLevel(logrus.InfoLevel)
		}

		return nil
	}

	// sysrunc-fs main-loop execution.
	app.Action = func(ctx *cli.Context) error {
		if err := implementations.ConfigureResourceCacheTTL(ctx.GlobalDuration("resource-cache-ttl"), ctx.GlobalIsSet("resource-cache-ttl")); err != nil {
			return err
		}

		logrus.Info("Starting sysrunc-fs")
		if err := writeSeccompProfiles(ctx.GlobalString("seccomp-profile-root")); err != nil {
			return fmt.Errorf("write FS seccomp profile: %w", err)
		}
		logrus.Infof("Edition: %s", edition)
		logrus.Infof("Version: %s", version)

		if commitId != "" {
			logrus.Infof("Commit-ID: %s", commitId)
		}

		err := libutils.CheckPidFile("sysrunc-fs", sysruncFsPidFile)
		if err != nil {
			return err
		}

		// Print key configuration knobs settings.
		if ctx.BoolT("allow-immutable-remounts") {
			logrus.Info("Initializing with 'allow-immutable-remounts' enabled")
		} else {
			logrus.Info("Initializing with 'allow-immutable-remounts' knob disabled (default)")
		}
		if ctx.Bool("allow-immutable-unmounts") {
			logrus.Info("Initializing with 'allow-immutable-unmounts' knob enabled (default)")
		} else {
			logrus.Info("Initializing with 'allow-immutable-unmounts' knob disabled")
		}
		if ctx.GlobalString("seccomp-fd-release") == "cont-exit" {
			logrus.Info("Seccomp-notify fd release policy set to container exit")
		}
		logrus.Infof("FUSE dir = %s", ctx.GlobalString("mountpoint"))

		// Construct sysrunc-fs services.
		var nsenterService = nsenter.NewNSenterService()
		var ioService = sysio.NewIOService(domain.IOOsFileService)
		var processService = process.NewProcessService()
		var handlerService = handler.NewHandlerService()
		var fuseServerService = fuse.NewFuseServerService()
		var containerStateService = state.NewContainerStateService()
		var syscallMonitorService = seccomp.NewSyscallMonitorService()
		var ipcService = ipc.NewIpcService()
		var mountService = mount.NewMountService()
		if ctx.Bool("session-recovery") {
			if err := syscallMonitorService.EnableRecovery(); err != nil {
				return err
			}
		}

		// Create the sysrunc run dir
		err = setupRunDir()
		if err != nil {
			return fmt.Errorf("failed to setup the sysrunc run dir: %v", err)
		}

		// Setup sysrunc-fs services.
		processService.Setup(ioService)

		nsenterService.Setup(processService, nil)

		handlerService.Setup(
			handler.DefaultHandlers,
			ctx.Bool("ignore-handler-errors"),
			containerStateService,
			nsenterService,
			processService,
			ioService,
		)

		if err := fuseServerService.Setup(
			ctx.GlobalString("mountpoint"),
			containerStateService,
			ioService,
			handlerService,
		); err != nil {
			return err
		}

		containerStateService.Setup(
			fuseServerService,
			processService,
			ioService,
			mountService,
		)

		mountService.Setup(
			containerStateService,
			handlerService,
			processService,
			nsenterService,
		)

		var recoveryState *recoveryRunner
		if ctx.Bool("session-recovery") {
			recoveryState, err = prepareRecovery(containerStateService, fuseServerService, ctx.GlobalString("mountpoint"), syscallMonitorService.RecoveryListenerCount())
			if err != nil {
				return err
			}
			defer recoveryState.events.Close()
		}
		binary, err := os.Executable()
		if err != nil {
			return err
		}
		workers := worker.NewSupervisor(context.Background(), binary)
		if err := workers.Start(); err != nil {
			return fmt.Errorf("start fs workers: %w", err)
		}
		defer workers.Close()
		fuseServerService.SetMountpointWorker(workers)
		if recoveryState != nil {
			for _, restored := range recoveryState.restored {
				if containerStateService.ContainerLookupById(restored.ID) == nil {
					continue // The checkpointed process exited before recovery.
				}
				if err := workers.PreRegister(restored.ID, ""); err != nil {
					return fmt.Errorf("restore FUSE pre-registration for %s: %w", restored.ID, err)
				}
				if err := workers.Register(worker.Container{
					ID: restored.ID, PID: int32(restored.PID), Ticker: restored.Ticker, Ctime: restored.Ctime,
					UID: restored.UID, UIDSize: restored.UIDSize, GID: restored.GID, GIDSize: restored.GIDSize,
					ProcRO: restored.ProcRO, ProcMask: restored.ProcMask,
					CgroupData: restored.Identity.CgroupData, PidNS: restored.Identity.Pidns,
					InitStartTime: restored.Identity.InitStartTime,
				}); err != nil {
					return fmt.Errorf("restore worker for %s: %w", restored.ID, err)
				}
			}
		}
		implementations.SetUUIDWorker(workers)
		implementations.SetLoadavgWorker(workers)
		implementations.SetProcSnapshotWorker(workers)
		implementations.SetVirtualSysctlWorker(workers)
		syscallMonitorService.SetUUIDReader(workers)
		syscallMonitorService.SetDiskstatsReader(workers)
		syscallMonitorService.SetSwapsReader(workers)
		syscallMonitorService.SetCPUInfoReader(workers)
		syscallMonitorService.SetMemInfoReader(workers)
		syscallMonitorService.SetSysinfoMemoryReader(workers)
		syscallMonitorService.SetUptimeReader(workers)
		syscallMonitorService.SetStatReader(workers)
		syscallMonitorService.SetResourceReader(workers)
		syscallMonitorService.SetProcHandlers(handlerService)
		implementations.SetProcSnapshotInvalidator(syscallMonitorService.InvalidateProcSnapshotPath)
		if endpoint, ok := ipcService.(interface{ SetWorkers(*worker.Supervisor) }); ok {
			endpoint.SetWorkers(workers)
		}
		if endpoint, ok := ipcService.(interface {
			SetProcSnapshots(interface {
				PrepareProcSnapshots(string)
				DropProcSnapshots(string, bool)
			})
		}); ok {
			endpoint.SetProcSnapshots(syscallMonitorService)
		}
		if recoveryState != nil {
			recoveryState.workers = workers
			if os.Getenv("SYSRUNC_FD_BROKER_SOCKET") != "" {
				ipcService.(interface{ SetCheckpoint(func() error) }).SetCheckpoint(func() error {
					return recoveryState.checkpointCrash(fuseServerService)
				})
			}
		}
		syscallMonitorService.Setup(
			nsenterService,
			containerStateService,
			processService,
			mountService,
			ctx.BoolT("allow-immutable-remounts"),
			ctx.Bool("allow-immutable-unmounts"),
			ctx.GlobalString("seccomp-fd-release"),
		)
		if recoveryState != nil {
			for _, restored := range recoveryState.restored {
				syscallMonitorService.PrepareProcSnapshots(restored.ID)
			}
		}

		if recoveryState != nil {
			if err := syscallMonitorService.RestoreSessions(); err != nil {
				return err
			}
		}
		ipcService.Setup(
			containerStateService,
			processService,
			ioService,
			ctx.GlobalString("mountpoint"),
		)
		if recoveryState != nil {
			watcher := ipcService.(interface{ WatchContainerExit(string) error })
			for _, restored := range recoveryState.restored {
				if containerStateService.ContainerLookupById(restored.ID) == nil {
					continue
				}
				if err := watcher.WatchContainerExit(restored.ID); err != nil {
					return fmt.Errorf("watch restored container %s: %w", restored.ID, err)
				}
			}
		}

		// If requested, launch cpu/mem profiling collection.
		profile, err := runProfiler(ctx)
		if err != nil {
			logrus.Fatal(err)
		}

		if recoveryState != nil {
			return runRecoverable(recoveryState, ipcService, fuseServerService, syscallMonitorService.Quiesce, profile)
		}

		// Launch exit handler (performs proper cleanup of sysrunc-fs upon
		// receiving termination signals).
		var exitChan = make(chan os.Signal, 1)
		signal.Notify(
			exitChan,
			syscall.SIGHUP,
			syscall.SIGINT,
			syscall.SIGTERM,
			syscall.SIGSEGV,
			syscall.SIGQUIT)
		go exitHandler(exitChan, fuseServerService, profile, workers)

		// TODO: Consider adding sync.Workgroups to ensure that all goroutines
		// are done with their in-fly tasks before exit()ing.

		systemd.SdNotify(false, systemd.SdNotifyReady)

		// Create sysrunc-fs pid file.
		err = libutils.CreatePidFile("sysrunc-fs", sysruncFsPidFile)
		if err != nil {
			return fmt.Errorf("failed to create sysfs.pid file: %s", err)
		}

		logrus.Info("Ready ...")

		if err := ipcService.Init(); err != nil {
			logrus.Errorf("failed to start sysrunc-fs: %v", err)
		}

		// Exited main event-loop. Delete pid file.
		if err := libutils.DestroyPidFile(sysruncFsPidFile); err != nil {
			logrus.Warnf("failed to destroy sysrunc-fs pid file: %v", err)
		}
		logrus.Info("Done.")

		return nil
	}

	if err := app.Run(os.Args); err != nil {
		logrus.Fatal(err)
	}
}

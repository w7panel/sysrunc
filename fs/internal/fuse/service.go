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

package fuse

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "bazil.org/fuse/fs/fstestutil"

	"github.com/sirupsen/logrus"
	"github.com/w7panel/sysrunc/fs/internal/domain"
)

type FuseServerService struct {
	stateIO      sync.RWMutex
	quiesced     bool
	sync.RWMutex                                   // servers map protection
	path         string                            // fs path to emulate -- "/" by default
	mountPoint   string                            // base mountpoint -- "/var/lib/sysruncfs" by default
	serversMap   map[string]*fuseServer            // tracks created fuse-servers
	css          domain.ContainerStateServiceIface // containerState service pointer
	ios          domain.IOServiceIface             // i/o service pointer
	hds          domain.HandlerServiceIface        // handler service pointer
	mountWorker  interface {
		PrepareMountpoint(context.Context, string) error
		RemoveMountpoint(context.Context, string) error
	}
}

func (fss *FuseServerService) SetMountpointWorker(w interface {
	PrepareMountpoint(context.Context, string) error
	RemoveMountpoint(context.Context, string) error
}) {
	fss.mountWorker = w
}

func (fss *FuseServerService) prepareMountpoint(path string) error {
	if fss.mountWorker != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := fss.mountWorker.PrepareMountpoint(ctx, path)
		cancel()
		return err
	}
	// Recovery restores existing FUSE mounts before the worker supervisor is
	// started. Runtime registrations always have a worker at this point.
	return fss.ios.NewIOnode("", path, 0600).MkdirAll()
}

func (fss *FuseServerService) removeMountpoint(path string) error {
	if fss.mountWorker != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := fss.mountWorker.RemoveMountpoint(ctx, path)
		cancel()
		if err == nil {
			return nil
		}
		logrus.Warnf("FUSE worker mountpoint removal failed, retrying locally: %v", err)
	}
	return os.Remove(path)
}

// FuseServerService constructor.
func NewFuseServerService() *FuseServerService {

	newServerService := &FuseServerService{
		serversMap: make(map[string]*fuseServer),
	}

	return newServerService
}

func (fss *FuseServerService) Setup(
	mp string,
	css domain.ContainerStateServiceIface,
	ios domain.IOServiceIface,
	hds domain.HandlerServiceIface) error {

	fss.css = css
	fss.ios = ios
	fss.hds = hds
	fss.mountPoint = mp

	if err := os.MkdirAll(mp, 0600); err != nil {
		return err
	}

	return nil
}

// FuseServerService destructor.
func (fss *FuseServerService) DestroyFuseService() {

	for k, _ := range fss.serversMap {
		fss.DestroyFuseServer(k)
	}

	if err := os.RemoveAll(fss.mountPoint); err != nil {
		logrus.Warnf("failed to remove %s: %s", fss.mountPoint, err)
	}
}

// Creates new fuse-server.
//
// serveCntr is the container on which the fuse server will listen.
// stateCntr is the container object tracking the state for the fuse accesses.
//
// Normally serveCntr and stateCntr refer to the same cntr object. However, if
// multiple containers want to share the same fuse state (as sysrunc-fs does for
// kubernetes pods), then this function may be called with different serveCntr
// objects but the same stateCntr object.
func (fss *FuseServerService) CreateFuseServer(serveCntr, stateCntr domain.ContainerIface) error {

	cntrId := serveCntr.ID()

	// A registration retry may arrive after the mount succeeded. Reuse that
	// server only when it still serves the same shared container state.
	fss.RLock()
	if existing, ok := fss.serversMap[cntrId]; ok {
		fss.RUnlock()
		if existing.container == stateCntr {
			return nil
		}
		logrus.Errorf("FuseServer to create is already present for container id %s",
			cntrId)
		return errors.New("FuseServer already present")
	}
	fss.RUnlock()

	// Create required mountpoint in host file-system.
	cntrMountpoint := filepath.Join(fss.mountPoint, cntrId)
	if err := fss.prepareMountpoint(cntrMountpoint); err != nil {
		return fmt.Errorf("prepare FUSE mountpoint %s: %w", cntrMountpoint, err)
	}

	srv := NewFuseServer(
		"/",
		cntrMountpoint,
		stateCntr,
		fss,
	)

	srv.(*fuseServer).resourceOwner = fss.hds.AcquireResourceOwner(stateCntr)
	initialized := false
	defer func() {
		if !initialized {
			fss.releaseResourceOwner(srv.(*fuseServer))
		}
	}()

	// Create new fuse-server.
	if err := srv.Create(); err != nil {
		return errors.New("FuseServer initialization error")
	}

	// Launch fuse-server in a separate goroutine and wait for 'ack' before
	// moving on.
	go srv.Run()
	if !srv.InitWait() {
		return errors.New("FuseServer InitWait error")
	}

	// Store newly created fuse-server.
	fss.Lock()
	fss.serversMap[cntrId] = srv.(*fuseServer)
	initialized = true
	fss.Unlock()

	logrus.Debugf("Created fuse server for container %s", cntrId)

	if serveCntr != stateCntr {
		logrus.Debugf("Fuse server for container %s shares state with container %s", cntrId, stateCntr.ID())
	}

	return nil
}

// Destroy a fuse-server.
func (fss *FuseServerService) DestroyFuseServer(cntrId string) error {

	// Ensure fuse-server to eliminate is present.
	fss.RLock()
	srv, ok := fss.serversMap[cntrId]
	if !ok {
		fss.RUnlock()
		logrus.Errorf("FuseServer to destroy is not present for container id %s",
			cntrId)
		return nil
	}
	fss.RUnlock()

	// Destroy fuse-server.
	if err := srv.Destroy(); err != nil {
		logrus.Errorf("FuseServer to destroy could not be eliminated for container id %s",
			cntrId)
		return nil
	}

	fss.releaseResourceOwner(srv)

	// Remove mountpoint dir from host file-system.
	cntrMountpoint := filepath.Join(fss.mountPoint, cntrId)
	if err := fss.removeMountpoint(cntrMountpoint); err != nil {
		logrus.Errorf("FuseServer mountpoint could not be eliminated for container id %s",
			cntrId)
		return nil
	}

	// Update state.
	fss.Lock()
	delete(fss.serversMap, cntrId)
	fss.Unlock()

	logrus.Debugf("Destroyed fuse server for container %s", cntrId)

	return nil
}

func (fss *FuseServerService) FuseServerCntrRegComplete(cntr domain.ContainerIface) error {

	cntrId := cntr.ID()

	// Ensure fuse-server to eliminate is present.
	fss.RLock()
	srv, ok := fss.serversMap[cntrId]
	if !ok {
		fss.RUnlock()
		logrus.Errorf("FuseServer to update is not present for container id %s",
			cntrId)
		return nil
	}
	fss.RUnlock()

	srv.SetCntrRegComplete()

	return nil
}

func (fss *FuseServerService) releaseResourceOwner(srv *fuseServer) {
	srv.resourceRelease.Do(func() { fss.hds.ReleaseResourceOwner(srv.resourceOwner) })
}

// StateContainer returns the shared emulation state for a graceful checkpoint.
func (fss *FuseServerService) StateContainer(id string) domain.ContainerIface {
	fss.RLock()
	defer fss.RUnlock()
	if srv := fss.serversMap[id]; srv != nil {
		return srv.container
	}
	return nil
}

// Quiesce drains handlers which read or change the emulated data store.
// Attribute lookups remain available while the restart checkpoint records devices.
func (fss *FuseServerService) Quiesce() {
	fss.stateIO.Lock()
	fss.quiesced = true
	fss.stateIO.Unlock()
}

// DetachForRestart removes host mountpoints without clearing objects that
// surviving container mounts can still reference until this process exits.
func (fss *FuseServerService) DetachForRestart() error {
	fss.RLock()
	defer fss.RUnlock()
	for _, server := range fss.serversMap {
		if err := unmountFuse(server.mountPoint); err != nil {
			return err
		}
		if err := os.Remove(server.mountPoint); err != nil {
			return err
		}
	}
	return nil
}

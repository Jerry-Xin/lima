//go:build darwin && !no_vz

// SPDX-FileCopyrightText: Copyright The Lima Authors
// SPDX-License-Identifier: Apache-2.0

package vz

import (
	"bufio"
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Code-Hex/vz/v3"
	"github.com/sirupsen/logrus"
)

// Only read the guest's MemAvailable over a dedicated management session.
// No forwarded agents, extra network interfaces or commands from the guest.
const memoryProbe = `exec /usr/bin/python3 -I -u -c '
import time
while True:
    with open("/proc/meminfo") as f:
        for line in f:
            if line.startswith("MemAvailable:"):
                print(int(line.split()[1])//1024)
                break
    time.sleep(0.25)
'`

func sandboxBalloon(ctx context.Context, vm *vz.VirtualMachine, dir string) {
	devices := vm.MemoryBalloonDevices()
	if len(devices) != 1 {
		return
	}
	dev, ok := devices[0].(*vz.VirtioTraditionalMemoryBalloonDevice)
	if !ok {
		return
	}
	target := 4096
	set := func(m int) {
		if m == target || ctx.Err() != nil || vm.State() != vz.VirtualMachineStateRunning {
			return
		}
		dev.SetTargetVirtualMachineMemorySize(uint64(m) << 20)
		target = m
		logrus.Infof("[cc-memory] VZ target %d MiB (device %d MiB)", m, dev.GetTargetVirtualMachineMemorySize()>>20)
	}
	first := true
	// Allow guest boot and Lima's SSH host key pinning before observing pressure.
	select {
	case <-ctx.Done():
		return
	case <-time.After(10 * time.Second):
	}
	for ctx.Err() == nil {
		cmd := exec.CommandContext(ctx, "/usr/bin/ssh", "-T", "-o", "ControlPath=none", "-o", "ControlMaster=no", "-o", "ForwardAgent=no", "-o", "ClearAllForwardings=yes", "-o", "ConnectTimeout=4", "-o", "ServerAliveInterval=4", "-o", "ServerAliveCountMax=2", "-F", filepath.Join(dir, "ssh.config"), "lima-cc-sandbox", memoryProbe)
		out, err := cmd.StdoutPipe()
		if err == nil && cmd.Start() == nil {
			scanner := bufio.NewScanner(out)
			scanner.Buffer(make([]byte, 128), 256)
			idle := time.Now()
			for scanner.Scan() {
				avail, err := strconv.Atoi(scanner.Text())
				if err != nil || avail < 0 || avail > 4096 {
					break
				}
				if first {
					first = false
					if avail >= 3500 {
						set(1024)
					} else if avail > 1000 {
						set(max(1024, 4096-((avail-600)/256)*256))
					}
					continue
				}
				if avail < 350 {
					set(4096)
					idle = time.Now()
				} else if target <= 1024 || avail < 800 {
					idle = time.Now()
				} else if time.Since(idle) > 20*time.Second {
					// Leave at least ~512 MiB for a burst. Re-evaluate after each change.
					giveBack := min(512, ((avail-512)/256)*256)
					set(max(1024, target-giveBack))
					idle = time.Now().Add(-18 * time.Second)
				}
			}
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
		if ctx.Err() != nil {
			return
		}
		// Avoid an out-of-memory kill if guest telemetry is unavailable.
		set(4096)
		select {
		case <-ctx.Done():
			return
		case <-time.After(4 * time.Second):
		}
	}
}

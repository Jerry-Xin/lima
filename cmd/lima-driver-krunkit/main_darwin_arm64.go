// SPDX-FileCopyrightText: Copyright The Lima Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"log"
	"os"
	"syscall"

	"github.com/lima-vm/lima/v2/pkg/driver/external/server"
	"github.com/lima-vm/lima/v2/pkg/driver/krunkit"
)

// To be used as an external driver for Lima.
func main() {
	// Keep the long-lived RPC server independent of a short-lived
	// launcher's process group, like the host agent and the VMM.
	if len(os.Args) > 1 && os.Args[1] == "--inst-dir" && syscall.Getpgrp() != os.Getpid() {
		if _, err := syscall.Setsid(); err != nil {
			log.Fatal(err)
		}
	}
	server.Serve(context.Background(), krunkit.New())
}

//go:build ios

package main

import (
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

func detectPlatformDeviceModel() string {
	// On iOS Simulator, hw.machine returns the host architecture (arm64/x86_64)
	// while SIMULATOR_MODEL_IDENTIFIER holds the simulated Apple model ID.
	if simID := strings.TrimSpace(os.Getenv("SIMULATOR_MODEL_IDENTIFIER")); simID != "" {
		if name := friendlyAppleModel(simID); name != "" {
			return name
		}
	}
	if machine, err := unix.Sysctl("hw.machine"); err == nil {
		if name := friendlyAppleModel(machine); name != "" {
			return name
		}
	}
	return "iPhone"
}

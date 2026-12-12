//go:build !ios && !android

package main

func detectPlatformDeviceModel() string {
	return ""
}

//go:build android

package main

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

func detectPlatformDeviceModel() string {
	marketName := firstAndroidProp(
		"ro.product.marketname",
		"ro.config.marketing_name",
		"ro.product.vendor.marketname",
		"ro.product.odm.marketname",
	)
	manufacturer := readAndroidProp("ro.product.manufacturer")
	brand := readAndroidProp("ro.product.brand")
	model := readAndroidProp("ro.product.model")
	return formatAndroidDeviceModel(marketName, manufacturer, brand, model)
}

func firstAndroidProp(keys ...string) string {
	for _, k := range keys {
		if v := cleanAndroidProp(readAndroidProp(k)); v != "" {
			return v
		}
	}
	return ""
}

func readAndroidProp(key string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/system/bin/getprop", key).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

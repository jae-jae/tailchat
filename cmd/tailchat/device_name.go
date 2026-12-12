package main

import (
	"os"
	"strings"
)

// detectDefaultDeviceName returns a human-friendly default device name for the
// current host. On iOS and Android, os.Hostname() typically returns "localhost",
// so we prefer the detected hardware/marketing model name instead.
func detectDefaultDeviceName() string {
	host, _ := os.Hostname()
	return resolveDefaultDeviceName(runtimePlatform(), detectPlatformDeviceModel(), host)
}

func resolveDefaultDeviceName(platform, platformModel, hostname string) string {
	if m := strings.TrimSpace(platformModel); m != "" && !isPlaceholderHostname(m) {
		return m
	}
	if h := strings.TrimSpace(hostname); h != "" && !isPlaceholderHostname(h) {
		return h
	}
	return "TailChat-" + platform
}

func isPlaceholderHostname(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "localhost", "localhost.localdomain", "ip6-localhost", "127.0.0.1", "::1":
		return true
	default:
		return false
	}
}

// friendlyAppleModel converts an Apple hardware identifier (e.g. "iPhone18,1",
// "iPad17,3") into its marketing model name. Unrecognized future identifiers
// fall back cleanly to their device family ("iPhone", "iPad", "iPod touch").
func friendlyAppleModel(identifier string) string {
	id := strings.TrimSpace(identifier)
	if id == "" {
		return ""
	}
	if name, ok := appleModelNames[id]; ok {
		return name
	}
	switch {
	case strings.HasPrefix(id, "iPhone"):
		return "iPhone"
	case strings.HasPrefix(id, "iPad"):
		return "iPad"
	case strings.HasPrefix(id, "iPod"):
		return "iPod touch"
	default:
		return ""
	}
}

// formatAndroidDeviceModel chooses the most user-friendly name from Android
// system properties (marketing name preferred, then manufacturer + model).
func formatAndroidDeviceModel(marketName, manufacturer, brand, model string) string {
	if m := cleanAndroidProp(marketName); m != "" {
		return m
	}
	mod := cleanAndroidProp(model)
	if mod == "" {
		return ""
	}
	maker := cleanAndroidProp(manufacturer)
	if maker == "" {
		maker = cleanAndroidProp(brand)
	}
	if maker == "" {
		return mod
	}
	// Avoid duplicating manufacturer/brand when model already includes it
	// (e.g. "Pixel 9 Pro" or "OnePlus CPH2583" or "Xiaomi 15").
	lowerMod := strings.ToLower(mod)
	lowerMaker := strings.ToLower(maker)
	if strings.HasPrefix(lowerMod, lowerMaker) || strings.HasPrefix(lowerMod, "pixel ") || lowerMod == "pixel" {
		return mod
	}
	// Capitalize all-lowercase manufacturer names like "google" -> "Google".
	if maker == lowerMaker && len(maker) > 0 {
		maker = strings.ToUpper(maker[:1]) + maker[1:]
	}
	return maker + " " + mod
}

func cleanAndroidProp(v string) string {
	s := strings.TrimSpace(v)
	switch strings.ToLower(s) {
	case "", "unknown", "none", "null", "localhost":
		return ""
	default:
		return s
	}
}

// appleModelNames maps Apple hw.machine / SIMULATOR_MODEL_IDENTIFIER values
// to human-readable marketing names (iOS 17+ supported devices and newer).
var appleModelNames = map[string]string{
	// iPhone
	"iPhone11,2": "iPhone XS",
	"iPhone11,4": "iPhone XS Max",
	"iPhone11,6": "iPhone XS Max",
	"iPhone11,8": "iPhone XR",
	"iPhone12,1": "iPhone 11",
	"iPhone12,3": "iPhone 11 Pro",
	"iPhone12,5": "iPhone 11 Pro Max",
	"iPhone12,8": "iPhone SE (2nd gen)",
	"iPhone13,1": "iPhone 12 mini",
	"iPhone13,2": "iPhone 12",
	"iPhone13,3": "iPhone 12 Pro",
	"iPhone13,4": "iPhone 12 Pro Max",
	"iPhone14,2": "iPhone 13 Pro",
	"iPhone14,3": "iPhone 13 Pro Max",
	"iPhone14,4": "iPhone 13 mini",
	"iPhone14,5": "iPhone 13",
	"iPhone14,6": "iPhone SE (3rd gen)",
	"iPhone14,7": "iPhone 14",
	"iPhone14,8": "iPhone 14 Plus",
	"iPhone15,2": "iPhone 14 Pro",
	"iPhone15,3": "iPhone 14 Pro Max",
	"iPhone15,4": "iPhone 15",
	"iPhone15,5": "iPhone 15 Plus",
	"iPhone16,1": "iPhone 15 Pro",
	"iPhone16,2": "iPhone 15 Pro Max",
	"iPhone17,1": "iPhone 16 Pro",
	"iPhone17,2": "iPhone 16 Pro Max",
	"iPhone17,3": "iPhone 16",
	"iPhone17,4": "iPhone 16 Plus",
	"iPhone17,5": "iPhone 16e",
	"iPhone18,1": "iPhone 17 Pro",
	"iPhone18,2": "iPhone 17 Pro Max",
	"iPhone18,3": "iPhone 17",
	"iPhone18,4": "iPhone Air",
	"iPhone18,5": "iPhone 17e",
	"iPhone19,2": "iPhone 18 Pro",
	"iPhone19,3": "iPhone 18 Pro Max",
	"iPhone19,4": "iPhone Duo",

	// iPad
	"iPad7,5":   "iPad (6th gen)",
	"iPad7,6":   "iPad (6th gen)",
	"iPad7,11":  "iPad (7th gen)",
	"iPad7,12":  "iPad (7th gen)",
	"iPad8,1":   "iPad Pro 11-inch",
	"iPad8,2":   "iPad Pro 11-inch",
	"iPad8,3":   "iPad Pro 11-inch",
	"iPad8,4":   "iPad Pro 11-inch",
	"iPad8,5":   "iPad Pro 12.9-inch",
	"iPad8,6":   "iPad Pro 12.9-inch",
	"iPad8,7":   "iPad Pro 12.9-inch",
	"iPad8,8":   "iPad Pro 12.9-inch",
	"iPad8,9":   "iPad Pro 11-inch",
	"iPad8,10":  "iPad Pro 11-inch",
	"iPad8,11":  "iPad Pro 12.9-inch",
	"iPad8,12":  "iPad Pro 12.9-inch",
	"iPad11,1":  "iPad mini (5th gen)",
	"iPad11,2":  "iPad mini (5th gen)",
	"iPad11,3":  "iPad Air (3rd gen)",
	"iPad11,4":  "iPad Air (3rd gen)",
	"iPad11,6":  "iPad (8th gen)",
	"iPad11,7":  "iPad (8th gen)",
	"iPad12,1":  "iPad (9th gen)",
	"iPad12,2":  "iPad (9th gen)",
	"iPad13,1":  "iPad Air (4th gen)",
	"iPad13,2":  "iPad Air (4th gen)",
	"iPad13,4":  "iPad Pro 11-inch (M1)",
	"iPad13,5":  "iPad Pro 11-inch (M1)",
	"iPad13,6":  "iPad Pro 11-inch (M1)",
	"iPad13,7":  "iPad Pro 11-inch (M1)",
	"iPad13,8":  "iPad Pro 12.9-inch (M1)",
	"iPad13,9":  "iPad Pro 12.9-inch (M1)",
	"iPad13,10": "iPad Pro 12.9-inch (M1)",
	"iPad13,11": "iPad Pro 12.9-inch (M1)",
	"iPad13,16": "iPad Air (M1)",
	"iPad13,17": "iPad Air (M1)",
	"iPad13,18": "iPad (10th gen)",
	"iPad13,19": "iPad (10th gen)",
	"iPad14,1":  "iPad mini (6th gen)",
	"iPad14,2":  "iPad mini (6th gen)",
	"iPad14,3":  "iPad Pro 11-inch (M2)",
	"iPad14,4":  "iPad Pro 11-inch (M2)",
	"iPad14,5":  "iPad Pro 12.9-inch (M2)",
	"iPad14,6":  "iPad Pro 12.9-inch (M2)",
	"iPad14,8":  "iPad Air 11-inch (M2)",
	"iPad14,9":  "iPad Air 11-inch (M2)",
	"iPad14,10": "iPad Air 13-inch (M2)",
	"iPad14,11": "iPad Air 13-inch (M2)",
	"iPad15,3":  "iPad Air 11-inch (M3)",
	"iPad15,4":  "iPad Air 11-inch (M3)",
	"iPad15,5":  "iPad Air 13-inch (M3)",
	"iPad15,6":  "iPad Air 13-inch (M3)",
	"iPad15,7":  "iPad (A16)",
	"iPad15,8":  "iPad (A16)",
	"iPad16,1":  "iPad mini (A17 Pro)",
	"iPad16,2":  "iPad mini (A17 Pro)",
	"iPad16,3":  "iPad Pro 11-inch (M4)",
	"iPad16,4":  "iPad Pro 11-inch (M4)",
	"iPad16,5":  "iPad Pro 13-inch (M4)",
	"iPad16,6":  "iPad Pro 13-inch (M4)",
	"iPad17,1":  "iPad Pro 11-inch (M5)",
	"iPad17,2":  "iPad Pro 11-inch (M5)",
	"iPad17,3":  "iPad Pro 13-inch (M5)",
	"iPad17,4":  "iPad Pro 13-inch (M5)",
}

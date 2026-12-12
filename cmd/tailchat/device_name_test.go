package main

import "testing"

func TestFriendlyAppleModel(t *testing.T) {
	tests := []struct {
		id   string
		want string
	}{
		{"iPhone16,1", "iPhone 15 Pro"},
		{"iPhone17,1", "iPhone 16 Pro"},
		{"iPhone17,2", "iPhone 16 Pro Max"},
		{"iPhone17,5", "iPhone 16e"},
		{"iPhone18,1", "iPhone 17 Pro"},
		{"iPhone18,2", "iPhone 17 Pro Max"},
		{"iPhone18,3", "iPhone 17"},
		{"iPhone18,4", "iPhone Air"},
		{"iPhone18,5", "iPhone 17e"},
		{"iPhone19,2", "iPhone 18 Pro"},
		{"iPhone19,3", "iPhone 18 Pro Max"},
		{"iPhone19,4", "iPhone Duo"},
		{"iPad15,3", "iPad Air 11-inch (M3)"},
		{"iPad16,1", "iPad mini (A17 Pro)"},
		{"iPad16,5", "iPad Pro 13-inch (M4)"},
		{"iPad17,3", "iPad Pro 13-inch (M5)"},
		// Unrecognized future models fall back cleanly to family name.
		{"iPhone22,1", "iPhone"},
		{"iPad20,4", "iPad"},
		{"iPod10,1", "iPod touch"},
		{"arm64", ""},
		{"", ""},
	}
	for _, tc := range tests {
		if got := friendlyAppleModel(tc.id); got != tc.want {
			t.Errorf("friendlyAppleModel(%q) = %q, want %q", tc.id, got, tc.want)
		}
	}
}

func TestFormatAndroidDeviceModel(t *testing.T) {
	tests := []struct {
		name         string
		marketName   string
		manufacturer string
		brand        string
		model        string
		want         string
	}{
		{
			name:         "prefers marketname when present",
			marketName:   "Xiaomi 15 Pro",
			manufacturer: "Xiaomi",
			brand:        "Xiaomi",
			model:        "2410DPN6CC",
			want:         "Xiaomi 15 Pro",
		},
		{
			name:         "pixel keeps clean model without duplicating google",
			marketName:   "",
			manufacturer: "Google",
			brand:        "google",
			model:        "Pixel 9 Pro",
			want:         "Pixel 9 Pro",
		},
		{
			name:         "prefixes manufacturer when model is opaque code",
			marketName:   "",
			manufacturer: "samsung",
			brand:        "samsung",
			model:        "SM-S938B",
			want:         "Samsung SM-S938B",
		},
		{
			name:         "does not duplicate manufacturer already in model",
			marketName:   "",
			manufacturer: "OnePlus",
			brand:        "OnePlus",
			model:        "OnePlus 13",
			want:         "OnePlus 13",
		},
		{
			name:         "ignores unknown placeholders",
			marketName:   "unknown",
			manufacturer: "unknown",
			brand:        "",
			model:        "localhost",
			want:         "",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatAndroidDeviceModel(tc.marketName, tc.manufacturer, tc.brand, tc.model); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestResolveDefaultDeviceName(t *testing.T) {
	if got := resolveDefaultDeviceName("ios", "iPhone 17 Pro", "localhost"); got != "iPhone 17 Pro" {
		t.Fatalf("got %q, want iPhone 17 Pro", got)
	}
	if got := resolveDefaultDeviceName("macos", "", "JMac-Studio-4.local"); got != "JMac-Studio-4.local" {
		t.Fatalf("got %q, want JMac-Studio-4.local", got)
	}
	if got := resolveDefaultDeviceName("ios", "", "localhost"); got != "TailChat-ios" {
		t.Fatalf("got %q, want TailChat-ios", got)
	}
	if got := resolveDefaultDeviceName("android", "", "localhost.localdomain"); got != "TailChat-android" {
		t.Fatalf("got %q, want TailChat-android", got)
	}
}

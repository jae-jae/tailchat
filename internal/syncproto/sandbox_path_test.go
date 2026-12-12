package syncproto

import "testing"

func TestRelocateIOSSandboxPath(t *testing.T) {
	tests := []struct {
		name        string
		stored      string
		currentBase string
		want        string
		wantOK      bool
	}{
		{
			name:        "device container UUID rotated",
			stored:      "/private/var/mobile/Containers/Data/Application/26828992-3D38-440C-BFC2-34F5D389778A/Documents/Downloads/Certificates.p12",
			currentBase: "/var/mobile/Containers/Data/Application/AAAAAAAA-BBBB-CCCC-DDDD-EEEEEEEEEEEE/Documents/Downloads",
			want:        "/var/mobile/Containers/Data/Application/AAAAAAAA-BBBB-CCCC-DDDD-EEEEEEEEEEEE/Documents/Downloads/Certificates.p12",
			wantOK:      true,
		},
		{
			name:        "simulator container UUID rotated",
			stored:      "/Users/dev/Library/Developer/CoreSimulator/Devices/1111/data/Containers/Data/Application/OLD-UUID/Documents/Downloads",
			currentBase: "/Users/dev/Library/Developer/CoreSimulator/Devices/1111/data/Containers/Data/Application/NEW-UUID/Documents/Downloads",
			want:        "/Users/dev/Library/Developer/CoreSimulator/Devices/1111/data/Containers/Data/Application/NEW-UUID/Documents/Downloads",
			wantOK:      true,
		},
		{
			name:        "same container UUID is no-op",
			stored:      "/var/mobile/Containers/Data/Application/SAME-UUID/Documents/Downloads/a.txt",
			currentBase: "/var/mobile/Containers/Data/Application/same-uuid/Documents/Downloads",
			want:        "/var/mobile/Containers/Data/Application/SAME-UUID/Documents/Downloads/a.txt",
			wantOK:      false,
		},
		{
			name:        "desktop path untouched",
			stored:      "/Users/alice/Downloads/report.pdf",
			currentBase: "/var/mobile/Containers/Data/Application/NEW-UUID/Documents/Downloads",
			want:        "/Users/alice/Downloads/report.pdf",
			wantOK:      false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := relocateIOSSandboxPath(tc.stored, tc.currentBase)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("relocateIOSSandboxPath(%q, %q) = (%q, %v), want (%q, %v)",
					tc.stored, tc.currentBase, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

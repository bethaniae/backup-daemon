package config

import (
	"path/filepath"
	"testing"
)

func TestResolveDataDir(t *testing.T) {
	env := func(values map[string]string) func(string) string {
		return func(k string) string { return values[k] }
	}
	tests := []struct {
		name string
		goos string
		env  map[string]string
		home string
		want string
	}{
		{
			name: "linux xdg",
			goos: "linux", env: map[string]string{"XDG_DATA_HOME": "/xdg"}, home: "/home/me",
			want: filepath.Join("/xdg", AppDirName),
		},
		{
			name: "linux fallback",
			goos: "linux", home: "/home/me",
			want: filepath.Join("/home/me", ".local", "share", AppDirName),
		},
		{
			name: "windows localappdata",
			goos: "windows", env: map[string]string{"LOCALAPPDATA": `C:\Users\me\AppData\Local`}, home: `C:\Users\me`,
			want: filepath.Join(`C:\Users\me\AppData\Local`, AppDirName),
		},
		{
			name: "override",
			goos: "linux", env: map[string]string{DataDirOverride: "/tmp/bm-test"}, home: "/home/me",
			want: "/tmp/bm-test",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ResolveDataDir(tt.goos, env(tt.env), tt.home); got != tt.want {
				t.Fatalf("ResolveDataDir = %q, want %q", got, tt.want)
			}
		})
	}
}

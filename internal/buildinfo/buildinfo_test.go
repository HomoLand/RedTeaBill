package buildinfo

import (
	"runtime/debug"
	"testing"
)

func TestResolveDefaults(t *testing.T) {
	info := resolve("", "", "", nil)
	if info.Version != "dev" {
		t.Fatalf("expected version dev, got %q", info.Version)
	}
	if info.Commit != "" || info.BuildDate != "" {
		t.Fatalf("expected empty commit/date, got %+v", info)
	}
	if info.RepoURL != RepoURL || info.License != License || info.LicenseURL != LicenseURL || info.Copyright != Copyright {
		t.Fatalf("unexpected static metadata: %+v", info)
	}
}

func TestResolveVCSFallback(t *testing.T) {
	bi := &debug.BuildInfo{
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "0123456789abcdef0123456789abcdef01234567"},
			{Key: "vcs.time", Value: "2026-12-30T01:02:03Z"},
		},
	}
	info := resolve("dev", "", "", bi)
	if info.Version != "dev" {
		t.Fatalf("expected dev, got %q", info.Version)
	}
	if info.Commit != "0123456" {
		t.Fatalf("expected short commit 0123456, got %q", info.Commit)
	}
	if info.BuildDate != "2026-12-30" {
		t.Fatalf("expected date 2026-12-30, got %q", info.BuildDate)
	}
}

func TestResolveLdflagsPrecedenceAndCommitTrim(t *testing.T) {
	bi := &debug.BuildInfo{
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
			{Key: "vcs.time", Value: "2025-01-01T00:00:00Z"},
		},
	}
	info := resolve("v1.2.3", "  abcdef1234567890  ", "2026-12-30", bi)
	if info.Version != "v1.2.3" {
		t.Fatalf("expected v1.2.3, got %q", info.Version)
	}
	if info.Commit != "abcdef1" {
		t.Fatalf("expected abcdef1, got %q", info.Commit)
	}
	if info.BuildDate != "2026-12-30" {
		t.Fatalf("expected 2026-12-30, got %q", info.BuildDate)
	}
}

func TestInfoString(t *testing.T) {
	cases := []struct {
		info Info
		want string
	}{
		{Info{Version: "v1.2.3", Commit: "abcdef1", BuildDate: "2026-12-30"}, "RedTeaBill v1.2.3 (abcdef1, 2026-12-30)"},
		{Info{Version: "dev", Commit: "abcdef1"}, "RedTeaBill dev (abcdef1)"},
		{Info{Version: "dev", BuildDate: "2026-12-30"}, "RedTeaBill dev (2026-12-30)"},
		{Info{Version: "dev"}, "RedTeaBill dev"},
		{Info{}, "RedTeaBill dev"},
	}
	for _, tc := range cases {
		if got := tc.info.String(); got != tc.want {
			t.Fatalf("String(%+v) = %q, want %q", tc.info, got, tc.want)
		}
	}
}

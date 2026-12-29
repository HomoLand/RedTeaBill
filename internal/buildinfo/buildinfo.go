package buildinfo

import (
	"fmt"
	"runtime/debug"
	"strings"
)

// Variables overridden at link time via -ldflags -X.
var (
	Version   = "dev"
	Commit    = ""
	BuildDate = ""
)

const (
	RepoURL    = "https://github.com/HomoLand/RedTeaBill"
	License    = "MITNC-1.0"
	LicenseURL = "https://github.com/HomoLand/RedTeaBill/blob/main/LICENSE"
	Copyright  = "© 2027 RedTeaBill Contributors"
)

// Info describes build, version, license, and repository metadata.
type Info struct {
	Version    string `json:"version"`
	Commit     string `json:"commit,omitempty"`
	BuildDate  string `json:"build_date,omitempty"`
	RepoURL    string `json:"repo_url"`
	License    string `json:"license"`
	LicenseURL string `json:"license_url"`
	Copyright  string `json:"copyright"`
}

// Current returns the resolved build info using ldflags values with debug.BuildInfo VCS fallback.
func Current() Info {
	bi, _ := debug.ReadBuildInfo()
	return resolve(Version, Commit, BuildDate, bi)
}

func resolve(version, commit, buildDate string, bi *debug.BuildInfo) Info {
	v := strings.TrimSpace(version)
	if v == "" {
		v = "dev"
	}
	c := strings.TrimSpace(commit)
	d := strings.TrimSpace(buildDate)

	if bi != nil {
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				if c == "" {
					c = strings.TrimSpace(s.Value)
				}
			case "vcs.time":
				if d == "" {
					val := strings.TrimSpace(s.Value)
					if len(val) >= 10 {
						d = val[:10]
					}
				}
			}
		}
	}

	c = shortCommit(c)
	return Info{
		Version:    v,
		Commit:     c,
		BuildDate:  d,
		RepoURL:    RepoURL,
		License:    License,
		LicenseURL: LicenseURL,
		Copyright:  Copyright,
	}
}

func shortCommit(raw string) string {
	c := strings.TrimSpace(raw)
	if len(c) > 7 {
		return c[:7]
	}
	return c
}

// String formats build metadata for CLI output (e.g. --version).
func (i Info) String() string {
	v := strings.TrimSpace(i.Version)
	if v == "" {
		v = "dev"
	}
	parts := make([]string, 0, 2)
	if c := strings.TrimSpace(i.Commit); c != "" {
		parts = append(parts, c)
	}
	if d := strings.TrimSpace(i.BuildDate); d != "" {
		parts = append(parts, d)
	}
	if len(parts) == 0 {
		return fmt.Sprintf("RedTeaBill %s", v)
	}
	return fmt.Sprintf("RedTeaBill %s (%s)", v, strings.Join(parts, ", "))
}

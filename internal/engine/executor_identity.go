package engine

import (
	"crypto/rand"
	"encoding/hex"
	"runtime/debug"
)

const modulePath = "github.com/RealZimboGuy/gopherflow"

// resolveExecutorName picks the name an engine node registers under.
// An explicit name wins, then a real hostname. Hosts that all report
// "localhost" (Cloud Run, some containers) get the revision, or "node",
// plus a random suffix so that several nodes stay distinguishable.
func resolveExecutorName(envName, hostname, kRevision string, suffix func() string) string {
	if envName != "" {
		return envName
	}
	if hostname != "" && hostname != "localhost" {
		return hostname
	}
	if kRevision != "" {
		return kRevision + "-" + suffix()
	}
	return "node-" + suffix()
}

// randomSuffix returns 4 random hex characters.
func randomSuffix() string {
	b := make([]byte, 2)
	if _, err := rand.Read(b); err != nil {
		return "0000"
	}
	return hex.EncodeToString(b)
}

// engineVersion reports the GopherFlow module version compiled into this
// binary, or "" when it is unknown (for example a local development build).
func engineVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	version := info.Main.Version
	for _, dep := range info.Deps {
		if dep.Path == modulePath {
			version = dep.Version
			if dep.Replace != nil && dep.Replace.Version != "" {
				version = dep.Replace.Version
			}
			break
		}
	}
	if version == "(devel)" {
		return ""
	}
	return version
}

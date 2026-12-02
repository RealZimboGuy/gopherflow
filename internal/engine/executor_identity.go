package engine

import (
	"crypto/rand"
	"encoding/hex"
	"regexp"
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
	return shortenVersion(version)
}

// pseudoVersion matches Go pseudo-versions: vX.Y.Z-<ts>-<sha>,
// vX.Y.Z-0.<ts>-<sha> and vX.Y.Z-pre.0.<ts>-<sha>, with optional +metadata.
var pseudoVersion = regexp.MustCompile(`^(v\d+\.\d+\.\d+)-(?:[0-9A-Za-z.-]*\.)?\d{14}-([0-9a-f]{12})(?:\+[0-9A-Za-z.-]+)?$`)

// shortenVersion turns a Go pseudo-version into vX.Y.Z-dev+<sha7> so it fits
// on a node card; release and pre-release versions are returned unchanged.
func shortenVersion(v string) string {
	m := pseudoVersion.FindStringSubmatch(v)
	if m == nil {
		return v
	}
	return m[1] + "-dev+" + m[2][:7]
}

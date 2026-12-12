package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/KevinTCoughlin/mc-dad-server/internal/platform"
)

// defaultPaperAPIBase is the base URL for the PaperMC Fill v3 downloads API.
const defaultPaperAPIBase = "https://fill.papermc.io/v3"

// paperUserAgent identifies this tool to the PaperMC Fill v3 API,
// which requires a descriptive User-Agent header on every request.
const paperUserAgent = "mc-dad-server (https://github.com/KevinTCoughlin/mc-dad-server)"

var stablePaperVersionPattern = regexp.MustCompile(`^\d+(\.\d+){1,2}$`)

// DefaultPaperVersion is the Paper release a new install uses. It is the
// --mc-version default and the ceiling for "latest": "latest" resolves to the
// newest stable release at or below it and never to a newer line.
const DefaultPaperVersion = "26.3"

// MinPaperBuild is the oldest Paper 26.3 build a new install will accept.
// It is the current stable 26.3 build, so installs cannot regress below it.
// Build 228 calls EntityDamageByBlockEvent for fire damage, build 229 stops a
// cancelled PotionSplashEvent from extinguishing fire, and build 233 samples
// the full respawn-radius square. Those fixes are included in this floor.
// Keep this in sync with PAPER_MIN_BUILD in the Containerfile.
const MinPaperBuild = 273

// OptInPaperVersion is a release newer than DefaultPaperVersion that is
// installed only when it is named explicitly (--mc-version 26.4). Paper marks
// every 26.4 build ALPHA, the first 26.4 boot upgrades the world irreversibly,
// and Geyser and Floodgate do not run on it yet. See
// docs/paper-compatibility.md.
const OptInPaperVersion = "26.4"

// MinOptInPaperBuild is the oldest Paper 26.4 build an explicit request will
// accept. Build 62 (2026-12-11) is the build this project boot-tested. Keep
// this in sync with PAPER_OPT_IN_MIN_BUILD in the Containerfile.
const MinOptInPaperBuild = 62

type paperVersionsResponse struct {
	Versions []struct {
		Version struct {
			ID string `json:"id"`
		} `json:"version"`
	} `json:"versions"`
}

type paperBuildResponse struct {
	ID        int `json:"id"`
	Downloads map[string]struct {
		Name      string `json:"name"`
		URL       string `json:"url"`
		Checksums struct {
			SHA256 string `json:"sha256"`
		} `json:"checksums"`
	} `json:"downloads"`
}

// PaperRelease is a Paper server JAR that passed the supported-version and
// build-floor checks.
type PaperRelease struct {
	Version  string
	Build    int
	Artifact Artifact
}

// PaperArtifact resolves the download URL and published SHA-256 for a Paper
// server JAR.
func PaperArtifact(ctx context.Context, version string) (Artifact, error) {
	rel, err := ResolvePaperRelease(ctx, version)
	if err != nil {
		return Artifact{}, err
	}
	return rel.Artifact, nil
}

// ResolvePaperRelease selects the Paper version and build a new install may use.
// "latest" is the newest stable release at or below DefaultPaperVersion.
// OptInPaperVersion is accepted only when it is named explicitly.
func ResolvePaperRelease(ctx context.Context, version string) (PaperRelease, error) {
	return resolvePaperRelease(ctx, version, defaultPaperAPIBase)
}

func paperArtifact(ctx context.Context, version, apiBase string) (Artifact, error) {
	rel, err := resolvePaperRelease(ctx, version, apiBase)
	if err != nil {
		return Artifact{}, err
	}
	return rel.Artifact, nil
}

func resolvePaperRelease(ctx context.Context, version, apiBase string) (PaperRelease, error) {
	if version == "latest" || version == "" {
		var err error
		version, err = paperLatestVersion(ctx, apiBase)
		if err != nil {
			return PaperRelease{}, err
		}
	} else if err := validateRequestedPaperVersion(version); err != nil {
		return PaperRelease{}, err
	}

	url := fmt.Sprintf("%s/projects/paper/versions/%s/builds/latest", apiBase, version)
	body, err := httpGet(ctx, url)
	if err != nil {
		return PaperRelease{}, fmt.Errorf("fetching Paper latest build: %w", err)
	}

	var build paperBuildResponse
	if err := json.Unmarshal(body, &build); err != nil {
		return PaperRelease{}, fmt.Errorf("parsing Paper latest build: %w", err)
	}

	if err := validatePaperBuild(version, build.ID); err != nil {
		return PaperRelease{}, err
	}

	dl, ok := build.Downloads["server:default"]
	if !ok || dl.URL == "" {
		return PaperRelease{}, fmt.Errorf("no download found for Paper %s latest build", version)
	}
	if dl.Checksums.SHA256 == "" {
		return PaperRelease{}, fmt.Errorf("the PaperMC API published no SHA-256 checksum for Paper %s build %d; refusing to download an unverified server JAR", version, build.ID)
	}

	return PaperRelease{
		Version: version,
		Build:   build.ID,
		Artifact: Artifact{
			URL:    dl.URL,
			SHA256: dl.Checksums.SHA256,
		},
	}, nil
}

// validateRequestedPaperVersion rejects snapshots and anything newer than
// DefaultPaperVersion, except OptInPaperVersion, before the installer contacts
// the build endpoint.
func validateRequestedPaperVersion(version string) error {
	if !isStablePaperVersion(version) {
		return fmt.Errorf("refusing Paper version %q: snapshots, previews, and release candidates are not installed", version)
	}
	if paperVersionNewer(version, DefaultPaperVersion) && !IsOptInPaperVersion(version) {
		return fmt.Errorf("refusing Paper version %q: newest supported release is %s (%s is an alpha opt-in)", version, DefaultPaperVersion, OptInPaperVersion)
	}
	return nil
}

// IsOptInPaperVersion reports whether version names OptInPaperVersion ("26.4"
// or "26.4.0"). Callers use it to print the alpha warning before installing.
func IsOptInPaperVersion(version string) bool {
	line, ok := paperLine(version)
	return ok && line == OptInPaperVersion
}

// validatePaperBuild enforces the build floor for the 26.3 and 26.4 lines.
// Older Minecraft releases use a different build sequence and are not compared.
func validatePaperBuild(version string, buildID int) error {
	floor, ok := minPaperBuildFor(version)
	if !ok {
		return nil
	}
	if buildID < floor {
		return fmt.Errorf("refusing Paper %s build %d: need build %d or newer", version, buildID, floor)
	}
	return nil
}

func paperLatestVersion(ctx context.Context, apiBase string) (string, error) {
	url := fmt.Sprintf("%s/projects/paper/versions", apiBase)
	body, err := httpGet(ctx, url)
	if err != nil {
		return "", fmt.Errorf("fetching Paper versions: %w", err)
	}

	var resp paperVersionsResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("parsing Paper versions: %w", err)
	}

	if len(resp.Versions) == 0 {
		return "", fmt.Errorf("no Paper versions found")
	}

	// Fill v3 returns versions newest-first, but "latest" is the newest stable
	// release that is still at or below DefaultPaperVersion. A numeric 26.4
	// id matches the stable pattern and must not win: 26.4 is opt-in only.
	var best string
	sawStable := false
	for _, version := range resp.Versions {
		id := version.Version.ID
		if !isStablePaperVersion(id) {
			continue
		}
		sawStable = true
		if paperVersionNewer(id, DefaultPaperVersion) {
			continue
		}
		if best == "" || paperVersionNewer(id, best) {
			best = id
		}
	}
	if best != "" {
		return best, nil
	}
	if !sawStable {
		return "", fmt.Errorf("no stable Paper versions found")
	}
	return "", fmt.Errorf("no Paper version at or below %s found", DefaultPaperVersion)
}

// minPaperBuildFor returns the oldest Paper build accepted for a version such
// as "26.4" or "26.4.0". Each line has its own floor. Older releases use
// different build sequences and have none.
func minPaperBuildFor(version string) (int, bool) {
	line, ok := paperLine(version)
	if !ok {
		return 0, false
	}
	switch line {
	case DefaultPaperVersion:
		return MinPaperBuild, true
	case OptInPaperVersion:
		return MinOptInPaperBuild, true
	default:
		return 0, false
	}
}

// paperLine returns the major.minor line of a first release: "26.4" for
// "26.4" and "26.4.0". A patch release (26.4.1) is a different build sequence
// and has no line here.
func paperLine(version string) (string, bool) {
	parts, ok := parsePaperVersion(version)
	if !ok || len(parts) < 2 || (len(parts) == 3 && parts[2] != 0) {
		return "", false
	}
	return fmt.Sprintf("%d.%d", parts[0], parts[1]), true
}

func paperVersionNewer(a, b string) bool {
	cmp, ok := comparePaperVersions(a, b)
	if !ok {
		return true
	}
	return cmp > 0
}

func comparePaperVersions(a, b string) (int, bool) {
	ap, aok := parsePaperVersion(a)
	bp, bok := parsePaperVersion(b)
	if !aok || !bok {
		return 0, false
	}
	n := max(len(ap), len(bp))
	for i := range n {
		av, bv := 0, 0
		if i < len(ap) {
			av = ap[i]
		}
		if i < len(bp) {
			bv = bp[i]
		}
		if av != bv {
			if av > bv {
				return 1, true
			}
			return -1, true
		}
	}
	return 0, true
}

func parsePaperVersion(version string) ([]int, bool) {
	if !isStablePaperVersion(version) {
		return nil, false
	}
	parts := strings.Split(version, ".")
	nums := make([]int, len(parts))
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil {
			return nil, false
		}
		nums[i] = n
	}
	return nums, true
}

func isStablePaperVersion(version string) bool {
	return stablePaperVersionPattern.MatchString(version)
}

// paperAPITimeout bounds PaperMC API calls. The download of the JAR itself
// uses the longer client in download.go.
const paperAPITimeout = 30 * time.Second

var paperAPIClient = &http.Client{Timeout: paperAPITimeout}

func httpGet(ctx context.Context, url string) ([]byte, error) {
	ctx, cancel := platform.WithTimeout(ctx, paperAPITimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", paperUserAgent)

	resp, err := paperAPIClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
	}

	return io.ReadAll(resp.Body)
}

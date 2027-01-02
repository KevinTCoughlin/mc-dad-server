package plugins

import (
	"context"
	"fmt"
	"net/url"

	"github.com/KevinTCoughlin/mc-dad-server/internal/verify"
)

// modrinthAPIBase is the Modrinth API root. Overridden in tests.
var modrinthAPIBase = "https://api.modrinth.com/v2"

// modrinthVersion is the subset of a Modrinth project version we need.
type modrinthVersion struct {
	VersionType string `json:"version_type"`
	Files       []struct {
		URL     string `json:"url"`
		Primary bool   `json:"primary"`
		Hashes  struct {
			SHA512 string `json:"sha512"`
		} `json:"hashes"`
	} `json:"files"`
}

// modrinthSource resolves the newest Paper release of a Modrinth project along
// with its published SHA-512. Modrinth lists versions newest first.
func modrinthSource(ctx context.Context, project string) (source, error) {
	var versions []modrinthVersion
	versionsURL := fmt.Sprintf("%s/project/%s/version?loaders=%s",
		modrinthAPIBase, url.PathEscape(project), url.QueryEscape(`["paper"]`))
	if err := getJSON(ctx, versionsURL, &versions); err != nil {
		return source{}, fmt.Errorf("fetching Modrinth versions for %s: %w", project, err)
	}

	for _, version := range versions {
		if version.VersionType != "release" {
			continue
		}
		for _, file := range version.Files {
			if file.Primary && file.URL != "" {
				return source{url: file.URL, expected: verify.Expected{SHA512: file.Hashes.SHA512}}, nil
			}
		}
	}

	return source{}, fmt.Errorf("no Paper release found for %s on Modrinth", project)
}

package release

import (
	"encoding/json"
	"errors"
	"regexp"

	"devops/internal/release/delivery"
)

const (
	semNumber = `(0|[1-9][0-9]*)`
	// Numeric prerelease identifiers cannot have leading zeroes. Build
	// metadata and identifiers containing letters or hyphens may have them.
	semPre = `(` + semNumber + `|[0-9]*[a-zA-Z-][a-zA-Z0-9-]*)`
)

var (
	helmLabel   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)
	helmVersion = regexp.MustCompile(`^` + semNumber + `\.` + semNumber + `\.` + semNumber +
		`(-` + semPre + `(\.` + semPre + `)*)?(\+[a-zA-Z0-9-]+(\.[a-zA-Z0-9-]+)*)?$`)
	helmDigest = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
	helmKey    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*(\.[A-Za-z_][A-Za-z0-9_-]*)*$`)
)

// Only omission preserves an existing configuration. Explicit null, partial
// objects and unknown keys (including inline values) are rejected.
type requestedHelm struct {
	config *delivery.Helm
}

func (h *requestedHelm) UnmarshalJSON(data []byte) error {
	var fields map[string]string
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	c := &delivery.Helm{
		Release: fields["release"], Chart: fields["chart"], Version: fields["version"],
		ChartDigest: fields["chart_digest"], ValuesDigest: fields["values_digest"], ImageKey: fields["image_key"],
	}
	if len(fields) != 6 || len(c.Release) > 53 || !helmLabel.MatchString(c.Release) ||
		len(c.Chart) > 63 || !helmLabel.MatchString(c.Chart) || !helmVersion.MatchString(c.Version) ||
		!helmDigest.MatchString(c.ChartDigest) || !helmDigest.MatchString(c.ValuesDigest) ||
		len(c.ImageKey) > 128 || !helmKey.MatchString(c.ImageKey) {
		return errors.New("invalid helm configuration")
	}
	h.config = c
	return nil
}

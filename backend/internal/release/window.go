package release

import (
	"encoding/json"
	"regexp"
	"time"

	"devops/internal/api"
)

// time.Parse alone accepts fractional seconds and noncanonical offsets.
var windowTime = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(Z|[+-]([01]\d|2[0-3]):[0-5]\d)$`)

func invalidWindow() error {
	return api.Fail(422, "invalid_deployment_window", "请检查部署窗口的起止时间、时区和有效范围")
}

func parseWindowTime(raw json.RawMessage) (*time.Time, error) {
	var value string
	if json.Unmarshal(raw, &value) != nil || !windowTime.MatchString(value) {
		return nil, invalidWindow()
	}
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return nil, invalidWindow()
	}
	return &t, nil
}

// Bounds relative to creation are checked against the database timestamp.
func parseWindow(from, until json.RawMessage) (*time.Time, *time.Time, error) {
	if from == nil && until == nil {
		return nil, nil, nil
	}
	start, err := parseWindowTime(from)
	if err != nil {
		return nil, nil, err
	}
	end, err := parseWindowTime(until)
	if err != nil || !start.Before(*end) {
		return nil, nil, invalidWindow()
	}
	return start, end, nil
}
